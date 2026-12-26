package airec

import (
	"cmp"
	"context"
	"database/sql"
	"math"
	"math/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	maxPool      = 40    // songs the check step reads
	everyoneLike = 50000 // Melon likes of "a song everybody knows"
	hiddenLike   = 1000  // below this a "hidden gem" is just obscure
)

// How the member's own songs were used: the server, not the AI, words this in the answer.
const (
	mineUsed    = "used"    // only their songs
	mineSimilar = "similar" // songs like theirs
	mineEmpty   = "empty"   // they have none, so others were picked
	mineNoMatch = "nomatch" // none of theirs fit, so others were picked
)

// gather runs the plan's tools and returns at most maxPool songs that keep every stated condition.
func gather(ctx context.Context, d Deps, u User, pl Plan, vec []float32) ([]Scored, string, error) {
	var own []int64
	var err error
	if pl.Mine != "" || pl.New {
		if own, err = ownSongs(ctx, d.DB, u.MemberID, pl.Mine); err != nil {
			return nil, "", err
		}
	}
	how := ""
	if pl.Mine != "" {
		if how = mineEmpty; len(own) > 0 {
			p, picked := pool{}, map[int64]bool{}
			var skip []int64
			if how = mineUsed; pl.Mine == "similar" {
				how, skip = mineSimilar, own
				if err := addOwnNeighbours(ctx, d.DB, p, pl.Cond, own); err != nil {
					return nil, "", err
				}
			} else {
				for _, id := range own {
					p.get(id)
					picked[id] = false
				}
			}
			songs, err := narrow(ctx, d, u, pl, p, picked, skip, nil)
			if err != nil || len(songs) > 0 {
				return songs, how, err
			}
			how = noMatch(pl)
		}
	}

	p, picked := pool{}, map[int64]bool{}
	if err := addLikeArtistCandidates(ctx, d.DB, p, &pl.Cond); err != nil {
		return nil, "", err
	}
	seeds, err := addSeedCandidates(ctx, d.DB, p, pl.Cond)
	if err != nil {
		return nil, "", err
	}
	near := len(p) > 0
	typed := pl.Cond.Songs
	ids, err := titleSongs(ctx, d.DB, pl.Cond, append(slices.Clone(typed), pl.Titles...))
	if err != nil {
		return nil, "", err
	}
	for i, id := range ids {
		if id == 0 {
			continue
		}
		p.get(id)
		if i >= len(typed) || !pl.Like { // a song named only as a reference stays in the pool just to tell whether it is pop
			picked[id] = picked[id] || i < len(typed)
		}
	}
	stated := pl.Cond
	stated.Songs, stated.LikeArtists, stated.ExcludeArtists = nil, nil, nil
	if !near || stated.HasConditions() { // songs like a named one need no general search
		if err := searchSongs(ctx, d.DB, p, pl); err != nil {
			return nil, "", err
		}
		if vec != nil && len(pl.Cond.Artists) == 0 {
			if err := addSemanticCandidates(ctx, d.DB, p, pl.Cond, vec); err != nil {
				return nil, "", err
			}
		}
	}
	var skip []int64
	if pl.New {
		skip = own
	}
	songs, err := narrow(ctx, d, u, pl, p, picked, skip, seeds)
	return songs, how, err
}

// noMatch is what to say when the member's songs were looked at but none fits.
func noMatch(pl Plan) string {
	if pl.Mine == "similar" { // nothing is wrong with their songs; there are just none like them
		return ""
	}
	return mineNoMatch
}

// addOwnNeighbours adds the songs nearest to the mean of the member's songs that meet the stated conditions.
// "+ 0" keeps the vector index out: it would return the nearest few and only then apply the conditions.
func addOwnNeighbours(ctx context.Context, db *sql.DB, p pool, q Query, own []int64) error {
	args := []any{q.WantMR, q.WantLive, own[:min(len(own), 50)], own}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	var id int64
	var sim float64
	return scan(ctx, db, `with v as materialized (select avg(embedding) a from song_embedding where song_info_id = any($3))
		select s.song_info_id, 1 - (e.embedding <=> v.a) from v cross join song_embedding e join song_info s using (song_info_id)
		where v.a is not null and s.deleted_at is null and s.song_info_id <> all($4)`+mrLive+hardWhere(q, arg)+
		` order by (e.embedding <=> v.a) + 0 limit `+strconv.Itoa(semLimit), args, func() []any { return []any{&id, &sim} }, func() { p.get(id).Sim = sim })
}

// ownSongs lists the member's songs, newest first: keep, sung, or both.
func ownSongs(ctx context.Context, db *sql.DB, memberID int64, from string) ([]int64, error) {
	if memberID <= 0 {
		return nil, nil
	}
	var id int64
	var out []int64
	err := scan(ctx, db, `select song_info_id from (
			select ks.song_info_id, ks.created_at from keep_song ks join keep_list kl using (keep_list_id)
				where kl.member_id = $1 and ks.deleted_at is null and kl.deleted_at is null and $2 <> 'sung'
			union all select song_info_id, created_at from member_action
				where member_id = $1 and action_type = 'SING' and deleted_at is null and $2 <> 'keep') a
		join song_info s using (song_info_id) where s.deleted_at is null
		group by 1 order by max(a.created_at) desc, 1 limit 1000`, []any{memberID, from}, func() []any { return []any{&id} }, func() { out = append(out, id) })
	return out, err
}

// sqlKey folds a title like squash: no bracketed parts, spaces, symbols or case.
func sqlKey(col string) string {
	return `lower(regexp_replace(regexp_replace(` + col + `, '[(\[{][^)\]}]*[)\]}]', '', 'g'), '[[:space:][:punct:]]', '', 'g'))`
}

// titleSongs finds each named song by its whole title (Korean or official English) and its singer; the plain recording wins
// over remixes. The ids line up with refs, 0 for a song we do not have.
func titleSongs(ctx context.Context, db *sql.DB, q Query, refs []SongRef) ([]int64, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	keys := make([]string, len(refs))
	for i, r := range refs {
		keys[i] = squash(r.Title)
	}
	type row struct {
		id                            int64
		title, key, en, artist, artEn string
	}
	var r row
	var rows []row
	if err := scan(ctx, db, `select * from (select s.song_info_id, s.song_name, `+sqlKey("s.song_name")+` k, `+sqlKey(`coalesce(nullif(f.name_en,''), substring(s.song_name from '\(([^)]*)\)'), '')`)+` en, s.artist_name, coalesce(f.artist_en,'')
			from song_info s left join song_foreign_name f using (song_info_id) where s.deleted_at is null`+mrLive+`
			order by coalesce(s.melon_likes,0) desc, length(s.song_name), s.song_info_id) a where k = any($3) or en = any($3)`,
		[]any{q.WantMR, q.WantLive, keys}, func() []any { return []any{&r.id, &r.title, &r.key, &r.en, &r.artist, &r.artEn} }, func() { rows = append(rows, r) }); err != nil {
		return nil, err
	}
	out := make([]int64, len(refs))
	for i, ref := range refs {
		match := func(r row) bool {
			return keys[i] != "" && (r.key == keys[i] || r.en == keys[i]) && (ref.Artist == "" || sameArtist(r.artist, ref.Artist) || squash(ref.Artist) != "" && squash(r.artEn) == squash(ref.Artist))
		}
		k := slices.IndexFunc(rows, func(r row) bool {
			return match(r) && remixTitle.MatchString(r.title) == remixTitle.MatchString(ref.Title)
		})
		if k < 0 {
			k = slices.IndexFunc(rows, match)
		}
		if k >= 0 {
			out[i] = rows[k].id
		}
	}
	return out, nil
}

// sameArtist compares a DB singer ("빅뱅/BIGBANG", "IVE(아이브)", "G-DRAGON, 빅뱅") with a typed name in either language.
func sameArtist(db, name string) bool {
	names := []string{squash(name)}
	if names[0] == "" {
		return false
	}
	if a := ArtistAlias(name); a != "" {
		names = append(names, squash(a))
	}
	parts := append(strings.FieldsFunc(db, func(r rune) bool { return strings.ContainsRune("/,&()[]+", r) }), db)
	return slices.ContainsFunc(parts, func(p string) bool {
		k := squash(p)
		return k != "" && (slices.Contains(names, k) || squash(ArtistAlias(p)) == names[0])
	})
}

// searchSongs is conditionQuery without the relaxed retry: stated conditions always hold, and songs with more Melon likes are drawn more often.
func searchSongs(ctx context.Context, db *sql.DB, p pool, pl Plan) error {
	q := pl.Cond
	args := []any{q.WantMR, q.WantLive}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	where := "s.deleted_at is null" + mrLive
	limit := condLimit
	if len(q.Artists) > 0 {
		where += " and s.artist_name = any(" + arg(q.Artists) + ")"
		limit = 2000 // one team's hits must not crowd out the others
	} else if pl.Fame == "everyone" {
		where += " and s.melon_likes >= " + strconv.Itoa(KnownMinLikes)
	} else if pl.Fame == "hidden" {
		where += " and s.melon_likes >= " + strconv.Itoa(hiddenLike) + " and s.melon_likes < " + strconv.Itoa(KnownMinLikes)
	}
	where += hardWhere(q, arg)
	var want []string
	for _, t := range append(slices.Clone(q.Tags), q.Vocal) {
		if slices.Contains(Tags, t) { // column names come only from the Tags constant
			want = append(want, "(case when s."+t+" then 1 else 0 end)")
		}
	}
	for _, t := range pl.ExcludeTags {
		if slices.Contains(Tags, t) {
			where += " and s." + t + " is not true"
		}
	}
	matched := ""
	if len(want) > 0 {
		matched = "(" + strings.Join(want, " + ") + ") desc, "
	}
	order := "coalesce(s.melon_likes,0) >= " + strconv.Itoa(KnownMinLikes) + " desc, -ln(1 - random()) / sqrt(coalesce(s.melon_likes,0) + 1)"
	if q.Popular { // the current chart, not a draw
		order = "coalesce(s.tj_score,0) + s.popularity desc, coalesce(s.melon_likes,0) desc"
	}
	var id int64
	return scan(ctx, db, `select s.song_info_id from song_info s where `+where+` order by `+matched+order+` limit `+strconv.Itoa(limit), args, func() []any { return []any{&id} }, func() { p.get(id) })
}

// remixTitle is a remix or another mix filed beside the song itself. A hit whose own title is "... Remix" has no brackets.
var remixTitle = regexp.MustCompile(`(?i)[(\[][^)\]]*\b(remix|mix)[)\]]|(?i)[(\[](piano|acoustic|japanese|english) ver`)

// misses reports whether c breaks a stated condition. known only counts what the DB really knows: a blank is not a miss.
func misses(q Query, c Candidate, known bool) bool {
	blank := func(empty bool) bool { return known && empty }
	if len(q.Artists) > 0 && !slices.ContainsFunc(q.Artists, func(a string) bool { return c.Artist == a || known && sameArtist(c.Artist, a) }) {
		return true
	}
	if st, ok := genderCheck(q, c); st && !ok && !blank(c.Gender == "") {
		return true
	}
	if st, ok := yearCheck(q, c); st && !ok && !blank(c.Year == 0) {
		return true
	}
	if st, hit := genreCheck(q, c); st && hit == "" && !blank(c.Genre == "") {
		return true
	}
	return q.Country != "" && c.Country != q.Country && !blank(c.Country == "") || q.WantMR && !c.IsMR || q.WantLive && !c.IsLive
}

// narrow scores the pool, drops what breaks the plan and keeps maxPool songs: named songs first, then by fame and mood match,
// then a draw that favours Melon likes (so the same question does not always get the same songs).
// picked holds the member's own songs, titles the AI named, and (true) titles the member typed; likes order them but never drop them.
func narrow(ctx context.Context, d Deps, u User, pl Plan, p pool, picked map[int64]bool, skip []int64, seeds []string) ([]Scored, error) {
	if len(p) == 0 {
		return nil, nil
	}
	q := pl.Cond
	scored, _, err := scorePool(ctx, d, u, q, p)
	if err != nil {
		return nil, err
	}
	isSeed := func(s Scored) bool { return slices.Contains(seeds, DedupeKey(s.Title, s.Artist)) }
	pops, err := popCap(ctx, d.DB, u, q, pl.Mine == "similar" || slices.ContainsFunc(scored, func(s Scored) bool { return isSeed(s) && Foreign(s.Candidate) }))
	if err != nil {
		return nil, err
	}
	if pops >= 20 { // pop was asked for: no limit, also not in this bigger pool
		pops = maxPool
	}
	isPicked := func(s Scored) bool { _, ok := picked[s.SongInfoID]; return ok }
	exempt := func(s Scored) bool { return isPicked(s) || slices.Contains(q.Artists, s.Artist) }
	scored = slices.DeleteFunc(scored, func(s Scored) bool {
		if misses(q, s.Candidate, isPicked(s)) || excluded(q, s.Artist) || slices.Contains(skip, s.SongInfoID) ||
			pl.Like && isSeed(s) ||
			slices.ContainsFunc(pl.ExcludeTags, func(t string) bool { return slices.Contains(s.Tags, t) }) {
			return true
		}
		if !isPicked(s) && remixTitle.MatchString(s.Title) {
			return true
		}
		return !exempt(s) && (pl.Fame == "everyone" && !Known(s.Candidate) ||
			pl.Fame == "hidden" && (Known(s.Candidate) || s.MelonLikes < hiddenLike) || pops == 0 && Foreign(s.Candidate))
	})
	best := -1.0
	for _, s := range scored {
		best = max(best, s.Sim, s.SeedSim)
	}
	type ranked struct {
		Scored
		tier, matched int
		draw          float64
	}
	rs := make([]ranked, len(scored))
	for i, s := range scored {
		s.Named = picked[s.SongInfoID]
		tier := 2
		switch {
		case s.Named:
			tier = -1
		case isPicked(s):
			tier = 0
		case pl.Fame == "hidden":
			if !Known(s.Candidate) && s.MelonLikes >= hiddenLike {
				tier = 1
			}
		case q.Popular || s.MelonLikes >= everyoneLike || pl.Fame == "" && Known(s.Candidate):
			tier = 1
		}
		sim := max(s.Sim, s.SeedSim)
		if sim < 0 {
			sim = best - 0.1 // found by conditions only: behind the closest songs, not behind all of them
		}
		rs[i] = ranked{s, tier, s.CondMatched, draw(d.Rand) / (math.Sqrt(s.MelonLikes+1) * math.Exp(20*(sim-best)))}
	}
	slices.SortFunc(rs, func(a, b ranked) int {
		if a.tier != b.tier && (a.tier <= 0 || b.tier <= 0) {
			return a.tier - b.tier
		}
		if a.matched != b.matched {
			return b.matched - a.matched
		}
		if a.tier != b.tier {
			return a.tier - b.tier
		}
		if q.Popular && a.TJ != b.TJ {
			return cmp.Compare(b.TJ, a.TJ)
		}
		return cmp.Or(cmp.Compare(a.draw, b.draw), cmp.Compare(a.SongInfoID, b.SongInfoID))
	})
	perNamed := max(1, (maxPool+len(q.Artists)-1)/max(len(q.Artists), 1))
	seen, per := map[string]bool{}, map[string]int{}
	var out, late []Scored
	take := func(s Scored) {
		k := DedupeKey(s.Title, s.Artist)
		if seen[k] {
			return
		}
		if !exempt(s) && Foreign(s.Candidate) {
			if pops == 0 {
				return
			}
			pops--
		}
		seen[k] = true
		per[s.Artist]++
		switch isNamed := slices.Contains(q.Artists, s.Artist); {
		case isNamed && per[s.Artist] > perNamed:
			late = append(late, s) // the other named singers go first
		case !isNamed && !isPicked(s) && per[s.Artist] > 3:
		default:
			out = append(out, s)
		}
	}
	var spare []Scored // songs most people know, for when the ones everybody knows are too few
	for _, r := range rs {
		if pl.Fame == "everyone" && r.tier == 2 && !exempt(r.Scored) {
			spare = append(spare, r.Scored)
			continue
		}
		take(r.Scored)
	}
	if len(out)+len(late) < maxCount {
		for _, s := range spare {
			take(s)
		}
	}
	out = append(out, late...)
	return out[:min(len(out), maxPool)], nil
}

// draw is the numerator of a weighted draw: dividing it by a song's weight and sorting ascending picks heavier songs more often.
func draw(r *rand.Rand) float64 {
	if r == nil { // tests: heaviest first
		return 1
	}
	return r.ExpFloat64()
}

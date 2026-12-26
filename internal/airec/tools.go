package airec

import (
	"context"
	"database/sql"
	"math"
	"math/rand"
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
			if how = mineUsed; pl.Mine == "similar" {
				how = mineSimilar
				near, err := SimilarToSet(ctx, d, u, own[:min(len(own), 50)], own, 100)
				if err != nil {
					return nil, "", err
				}
				for _, s := range near {
					p.get(s.SongInfoID).Sim = s.Sim
				}
			} else {
				for _, id := range own {
					p.get(id)
					picked[id] = true
				}
			}
			songs, err := narrow(ctx, d, u, pl, p, picked, nil, nil)
			if err != nil || len(songs) > 0 {
				return songs, how, err
			}
			how = mineNoMatch
		}
	}

	p, picked := pool{}, map[int64]bool{} // picked: songs the AI or the member named; likes order them but never drop them
	if err := addLikeArtistCandidates(ctx, d.DB, p, &pl.Cond); err != nil {
		return nil, "", err
	}
	seeds, err := addSeedCandidates(ctx, d.DB, p, pl.Cond)
	if err != nil {
		return nil, "", err
	}
	named := pl.Titles
	if !pl.Like {
		named = append(slices.Clone(pl.Cond.Songs), named...)
		seeds = nil
	}
	ids, err := titleSongs(ctx, d.DB, pl.Cond, named)
	if err != nil {
		return nil, "", err
	}
	for _, id := range ids {
		p.get(id)
		picked[id] = true
	}
	stated := pl.Cond
	stated.Songs, stated.LikeArtists, stated.ExcludeArtists = nil, nil, nil
	if len(p) == len(ids) || stated.HasConditions() { // songs like a named one need no general search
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

// titleSongs finds each named song by its whole title (Korean or official English) and its singer; the plain recording wins over remixes.
func titleSongs(ctx context.Context, db *sql.DB, q Query, refs []SongRef) ([]int64, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	keys := make([]string, len(refs))
	for i, r := range refs {
		keys[i] = squash(r.Title)
	}
	type row struct {
		id                     int64
		key, en, artist, artEn string
	}
	var r row
	var rows []row
	if err := scan(ctx, db, `select * from (select s.song_info_id, `+sqlKey("s.song_name")+` k, `+sqlKey("coalesce(f.name_en,'')")+` en, s.artist_name, coalesce(f.artist_en,'')
			from song_info s left join song_foreign_name f using (song_info_id) where s.deleted_at is null`+mrLive+`
			order by coalesce(s.melon_likes,0) desc, length(s.song_name), s.song_info_id) a where k = any($3) or en = any($3)`,
		[]any{q.WantMR, q.WantLive, keys}, func() []any { return []any{&r.id, &r.key, &r.en, &r.artist, &r.artEn} }, func() { rows = append(rows, r) }); err != nil {
		return nil, err
	}
	var out []int64
	for i, ref := range refs {
		k := slices.IndexFunc(rows, func(r row) bool {
			return keys[i] != "" && (r.key == keys[i] || r.en == keys[i]) && (ref.Artist == "" || sameArtist(r.artist, ref.Artist) || squash(r.artEn) == squash(ref.Artist))
		})
		if k >= 0 && !slices.Contains(out, rows[k].id) {
			out = append(out, rows[k].id)
		}
	}
	return out, nil
}

// sameArtist compares a DB singer ("빅뱅/BIGBANG", "IVE(아이브)", "G-DRAGON, 빅뱅") with a typed name in either language.
func sameArtist(db, name string) bool {
	names := []string{squash(name)}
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
	var id int64
	return scan(ctx, db, `select s.song_info_id from song_info s where `+where+` order by `+matched+`coalesce(s.melon_likes,0) >= `+strconv.Itoa(KnownMinLikes)+
		` desc, -ln(1 - random()) / sqrt(coalesce(s.melon_likes,0) + 1) limit `+strconv.Itoa(limit), args, func() []any { return []any{&id} }, func() { p.get(id) })
}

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
func narrow(ctx context.Context, d Deps, u User, pl Plan, p pool, picked map[int64]bool, skip []int64, seeds []string) ([]Scored, error) {
	if len(p) == 0 {
		return nil, nil
	}
	q := pl.Cond
	scored, _, err := scorePool(ctx, d, u, q, p)
	if err != nil {
		return nil, err
	}
	pops, err := popCap(ctx, d.DB, u, q, false)
	if err != nil {
		return nil, err
	}
	exempt := func(s Scored) bool { return picked[s.SongInfoID] || slices.Contains(q.Artists, s.Artist) }
	scored = slices.DeleteFunc(scored, func(s Scored) bool {
		if misses(q, s.Candidate, picked[s.SongInfoID]) || excluded(q, s.Artist) || slices.Contains(skip, s.SongInfoID) ||
			slices.Contains(seeds, DedupeKey(s.Title, s.Artist)) ||
			slices.ContainsFunc(pl.ExcludeTags, func(t string) bool { return slices.Contains(s.Tags, t) }) {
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
	rs, top := make([]ranked, len(scored)), 0
	for i, s := range scored {
		tier := 2
		switch {
		case picked[s.SongInfoID]:
			tier = 0
		case s.MelonLikes >= everyoneLike || pl.Fame == "" && Known(s.Candidate) || pl.Fame == "hidden":
			tier = 1
		}
		if tier < 2 {
			top++
		}
		sim := max(s.Sim, s.SeedSim)
		if sim < 0 {
			sim = best - 0.1 // found by conditions only: behind the closest songs, not behind all of them
		}
		rs[i] = ranked{s, tier, s.CondMatched, draw(d.Rand) / (math.Sqrt(s.MelonLikes+1) * math.Exp(20*(sim-best)))}
	}
	slices.SortFunc(rs, func(a, b ranked) int {
		if a.tier != b.tier && (a.tier == 0 || b.tier == 0) {
			return a.tier - b.tier
		}
		if a.matched != b.matched {
			return b.matched - a.matched
		}
		if a.tier != b.tier {
			return a.tier - b.tier
		}
		if a.draw != b.draw {
			if a.draw < b.draw {
				return -1
			}
			return 1
		}
		return int(a.SongInfoID - b.SongInfoID)
	})
	perNamed := max(1, (maxPool+len(q.Artists)-1)/max(len(q.Artists), 1))
	seen, per := map[string]bool{}, map[string]int{}
	var out, late []Scored
	for _, r := range rs {
		s, k := r.Scored, DedupeKey(r.Title, r.Artist)
		if seen[k] || pl.Fame == "everyone" && r.tier == 2 && !exempt(s) && top >= maxCount {
			continue
		}
		if !exempt(s) && Foreign(s.Candidate) {
			if pops == 0 {
				continue
			}
			pops--
		}
		seen[k] = true
		per[s.Artist]++
		switch isNamed := slices.Contains(q.Artists, s.Artist); {
		case isNamed && per[s.Artist] > perNamed:
			late = append(late, s) // the other named singers go first
		case !isNamed && !picked[s.SongInfoID] && per[s.Artist] > 3:
		default:
			out = append(out, s)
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

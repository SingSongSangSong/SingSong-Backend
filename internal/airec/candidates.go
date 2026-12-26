package airec

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	condLimit = 300
	semLimit  = 100
)

// KnownFirst orders known songs (KnownMinLikes) first and shuffles them, leaving the rest to the following order-by keys.
// melon_likes is unqualified: use it only where song_info is the one table with that column.
var (
	knownDesc  = "coalesce(melon_likes,0) >= " + strconv.Itoa(KnownMinLikes) + " desc"
	KnownFirst = knownDesc + ", case when coalesce(melon_likes,0) >= " + strconv.Itoa(KnownMinLikes) + " then random() end"
)

// pool collects candidates by song_info_id; every score input starts at "none".
type pool map[int64]*Candidate

func (p pool) get(id int64) *Candidate {
	c := p[id]
	if c == nil {
		c = &Candidate{SongInfoID: id, Sim: -1, SeedSim: -1, PersonalSim: -1}
		p[id] = c
	}
	return c
}

func (p pool) ids() []int64 {
	out := make([]int64, 0, len(p))
	for id := range p {
		out = append(out, id)
	}
	return out
}

// scan runs q and calls f for each row.
func scan(ctx context.Context, db *sql.DB, q string, args []any, dst func() []any, f func()) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(dst()...); err != nil {
			return err
		}
		f()
	}
	return rows.Err()
}

const mrLive = ` and (s.is_mr is not true or $1) and (s.is_live is not true or $2)`

// addConditionCandidates runs the hard/soft condition query; with fewer than 20 hits it retries with artists only.
func addConditionCandidates(ctx context.Context, db *sql.DB, p pool, q Query) error {
	n, err := conditionQuery(ctx, db, p, q, true)
	if err != nil || n >= 20 {
		return err
	}
	if len(q.Genres) == 0 && q.Country == "" && q.Gender == "" && q.YearFrom == 0 && q.YearTo == 0 {
		return nil // nothing to relax
	}
	_, err = conditionQuery(ctx, db, p, q, false)
	return err
}

// hardWhere is the SQL for the conditions a song must meet.
func hardWhere(q Query, arg func(any) string) (where string) {
	if g := genderName[q.Gender]; g != "" {
		where += " and s.artist_gender = " + arg(g)
	}
	if q.YearFrom != 0 {
		where += " and s.year >= " + arg(q.YearFrom)
	}
	if q.YearTo != 0 {
		where += " and s.year <= " + arg(q.YearTo)
	}
	if q.Country != "" {
		where += " and s.country = " + arg(q.Country)
	}
	if len(q.Genres) > 0 {
		// Melon stores compound genres like "발라드, 국내드라마"; match any part.
		where += " and exists (select 1 from unnest(string_to_array(s.genre, ',')) g where btrim(g, E' \n\r\t') = any(" + arg(q.Genres) + "))"
	}
	return where
}

func conditionQuery(ctx context.Context, db *sql.DB, p pool, q Query, allHard bool) (int, error) {
	args := []any{q.WantMR, q.WantLive}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	where := "s.deleted_at is null" + mrLive
	if len(q.Artists) > 0 {
		where += " and s.artist_name = any(" + arg(q.Artists) + ")"
	}
	if q.SingGender == "male" || q.SingGender == "female" { // same rule as SingGenderOK
		where += " and s.artist_gender = any(" + arg([]string{genderName[q.SingGender], genderName["mixed"]}) + ")"
	}
	if allHard {
		where += hardWhere(q, arg)
	}
	soft := []string{} // ordering only; CondMatched/CondTotal are computed in Go by condCounts
	for _, t := range q.Tags {
		if slices.Contains(Tags, t) { // column names come only from the Tags constant
			soft = append(soft, "s."+t+" is true")
		}
	}
	if q.Vocal == "high" || q.Vocal == "low" {
		soft = append(soft, "s."+q.Vocal+" is true")
	}
	known := KnownFirst
	if q.Popular { // a 인기 request wants the current hits, not a random draw
		known = knownDesc
	}
	matched := ""
	if len(soft) > 0 {
		parts := make([]string, len(soft))
		for i, e := range soft {
			parts[i] = "(case when " + e + " then 1 else 0 end)"
		}
		matched = "(" + strings.Join(parts, " + ") + ") desc,"
	}
	var id int64
	n := 0
	err := scan(ctx, db, `select s.song_info_id from song_info s where `+where+
		` order by `+matched+known+`, coalesce(s.tj_score,0) + s.popularity desc, coalesce(s.melon_likes,0) desc limit `+strconv.Itoa(condLimit),
		args, func() []any { return []any{&id} }, func() {
			p.get(id)
			n++
		})
	return n, err
}

func addSemanticCandidates(ctx context.Context, db *sql.DB, p pool, q Query, vec []float32) error {
	var id int64
	var sim float64
	return scan(ctx, db, `select s.song_info_id, 1 - (e.embedding <=> $3::vector) from song_embedding e
		join song_info s using (song_info_id) where s.deleted_at is null`+mrLive+
		` order by e.embedding <=> $3::vector limit `+strconv.Itoa(semLimit),
		[]any{q.WantMR, q.WantLive, VectorLiteral(vec)}, func() []any { return []any{&id, &sim} }, func() { p.get(id).Sim = sim })
}

// addSeedCandidates finds each named song by trigram match, then adds its vector neighbours and the same artist's songs.
// It returns the seeds' DedupeKeys: song_info lists one song in several rows (MR, live, re-listed), and none may be recommended back.
func addSeedCandidates(ctx context.Context, db *sql.DB, p pool, q Query) ([]string, error) {
	var seeds []string
	for _, ref := range q.Songs[:min(len(q.Songs), 3)] {
		var seedID int64
		var title, artist string
		// the same title counts as equal however it is spaced ("붉은노을" is filed as 붉은 노을); then the most liked one is meant
		err := db.QueryRowContext(ctx, `select song_info_id, song_name, artist_name from (select *, case when $3::text <> '' and `+sqlKey("song_name")+` = $3 then 1
				else similarity(song_name, $1) end sim from song_info where deleted_at is null) s
			where ($1::text = '' or sim > 0.3) and ($2::text = '' or similarity(artist_name, $2) > 0.3)
			order by sim + similarity(artist_name, $2) desc, coalesce(melon_likes,0) desc, coalesce(tj_score,0) desc, length(song_name) limit 1`, ref.Title, ref.Artist, squash(ref.Title)).Scan(&seedID, &title, &artist)
		// "Spring Day" is filed as 봄날, and a lookalike title must not win over it
		if (err == nil || err == sql.ErrNoRows) && ref.Title != "" && !hangul.MatchString(ref.Title) && squash(title) != squash(ref.Title) {
			enErr := db.QueryRowContext(ctx, `select s.song_info_id, s.song_name, s.artist_name from song_foreign_name f join song_info s using (song_info_id)
				where s.deleted_at is null and lower(replace(f.name_en, ' ', '')) = lower(replace($1, ' ', ''))
				and ($2 = '' or lower(f.artist_en) = lower($2) or similarity(s.artist_name, $2) > 0.3)
				order by coalesce(s.melon_likes, 0) desc, s.song_info_id limit 1`, ref.Title, ref.Artist).Scan(&seedID, &title, &artist)
			if enErr != sql.ErrNoRows {
				err = enErr
			}
		}
		if err == sql.ErrNoRows || ref.Title == "" && ref.Artist == "" {
			continue
		} else if err != nil {
			return nil, err
		}
		seeds = append(seeds, DedupeKey(title, artist))
		var id int64
		var sim float64
		// The seed vector is a scalar subquery so the order-by can use the HNSW index.
		const seedVec = `(select embedding from song_embedding where song_info_id = $3)`
		if err := scan(ctx, db, `select s.song_info_id, 1 - (n.embedding <=> `+seedVec+`) from song_embedding n
			join song_info s on s.song_info_id = n.song_info_id
			where n.song_info_id <> $3 and exists (select 1 from song_embedding where song_info_id = $3) and s.deleted_at is null`+mrLive+` order by n.embedding <=> `+seedVec+` limit `+strconv.Itoa(semLimit),
			[]any{q.WantMR, q.WantLive, seedID}, func() []any { return []any{&id, &sim} }, func() {
				c := p.get(id)
				c.SeedSim, c.SeedTitle = max(c.SeedSim, sim), title
			}); err != nil {
			return nil, err
		}
		if err := scan(ctx, db, `select s.song_info_id from song_info s where s.deleted_at is null and s.artist_name = $3 and s.song_info_id <> $4`+mrLive+
			` order by coalesce(s.tj_score,0) + s.popularity desc limit 30`,
			[]any{q.WantMR, q.WantLive, artist, seedID}, func() []any { return []any{&id} }, func() {
				if c := p.get(id); c.SeedTitle == "" {
					c.SeedTitle = title
				}
			}); err != nil {
			return nil, err
		}
	}
	return seeds, nil
}

// addLikeArtistCandidates seeds with the mean vector of each liked artist's 10 most popular embedded songs.
// An artist with no embedded song lends its most common genre and singer gender to q instead (only where q states none),
// so it must run before addConditionCandidates.
func addLikeArtistCandidates(ctx context.Context, db *sql.DB, p pool, q *Query) error {
	for _, artist := range q.LikeArtists[:min(len(q.LikeArtists), 3)] {
		var vec sql.NullString
		if err := db.QueryRowContext(ctx, `select avg(e.embedding)::text from (select e.embedding from song_embedding e
			join song_info s using (song_info_id) where s.artist_name = $1 and s.deleted_at is null
			order by coalesce(s.tj_score,0) + s.popularity desc limit 10) e`, artist).Scan(&vec); err != nil {
			return err
		}
		if !vec.Valid {
			if err := likeArtistConditions(ctx, db, q, artist); err != nil {
				return err
			}
			continue
		}
		var id int64
		var sim float64
		if err := scan(ctx, db, `select s.song_info_id, 1 - (e.embedding <=> $3::vector) from song_embedding e
			join song_info s using (song_info_id) where s.deleted_at is null and s.artist_name <> all($4)`+mrLive+
			` order by e.embedding <=> $3::vector limit `+strconv.Itoa(semLimit),
			// non-nil slice: a NULL array would make "<> all" drop every row
			[]any{q.WantMR, q.WantLive, vec.String, append([]string{}, q.ExcludeArtists...)}, func() []any { return []any{&id, &sim} }, func() {
				c := p.get(id)
				if sim > c.SeedSim {
					c.SeedSim, c.SeedTitle = sim, artist
				}
			}); err != nil {
			return err
		}
	}
	return nil
}

func likeArtistConditions(ctx context.Context, db *sql.DB, q *Query, artist string) error {
	var genre, gender sql.NullString
	err := db.QueryRowContext(ctx, `select
		(select trim(split_part(genre, ',', 1)) from song_info where artist_name = $1 and deleted_at is null and coalesce(genre,'') <> ''
			group by 1 order by count(*) desc limit 1),
		(select artist_gender from song_info where artist_name = $1 and deleted_at is null and artist_gender = any($2)
			group by 1 order by count(*) desc limit 1)`, artist, []string{genderName["male"], genderName["female"], genderName["mixed"]}).Scan(&genre, &gender)
	if err != nil {
		return err
	}
	if len(q.Genres) == 0 && genre.String != "" {
		q.Genres = []string{genre.String}
	}
	for k, v := range genderName {
		if q.Gender == "" && gender.String == v {
			q.Gender = k
		}
	}
	return nil
}

func tagSelect() string {
	parts := make([]string, len(Tags))
	for i, t := range Tags {
		parts[i] = "case when s." + t + " then '" + t + "' end"
	}
	return "array_to_string(array_remove(array[" + strings.Join(parts, ",") + "], null), ',')"
}

// enrich fills song fields, popularity inputs, reviews and personal similarity with one query each over the whole pool.
func enrich(ctx context.Context, db *sql.DB, p pool, q Query, u User, now time.Time, pv []float32) error {
	ids := p.ids()
	var id int64
	var f float64
	var tags, country string
	countries := map[int64]string{}
	c := &Candidate{}
	if err := scan(ctx, db, `select s.song_info_id, s.song_name, s.artist_name, coalesce(s.genre,''), coalesce(s.artist_gender,''), coalesce(s.year,0),
		coalesce(s.is_mr,false), coalesce(s.is_live,false), coalesce(s.tj_score,0) + coalesce(s.popularity,0), coalesce(s.melon_likes,0), coalesce(s.country,''), `+tagSelect()+`
		from song_info s where s.song_info_id = any($1)`, []any{ids},
		func() []any {
			return []any{&id, &c.Title, &c.Artist, &c.Genre, &c.Gender, &c.Year, &c.IsMR, &c.IsLive, &c.TJ, &c.MelonLikes, &country, &tags}
		}, func() {
			d := p[id]
			countries[id] = country
			d.Title, d.Artist, d.Genre, d.Gender, d.Year, d.IsMR, d.IsLive, d.TJ, d.MelonLikes, d.Country = c.Title, c.Artist, c.Genre, c.Gender, c.Year, c.IsMR, c.IsLive, c.TJ, c.MelonLikes, country
			d.Tags = nil
			if tags != "" {
				d.Tags = strings.Split(tags, ",")
			}
		}); err != nil {
		return err
	}
	since := now.AddDate(0, 0, -90)
	if err := scan(ctx, db, `select song_info_id, sum(action_score) from member_action where song_info_id = any($1) and deleted_at is null and created_at >= $2 group by 1`,
		[]any{ids, since}, func() []any { return []any{&id, &f} }, func() { p[id].Actions = f }); err != nil {
		return err
	}
	var e, h int
	if err := scan(ctx, db, `select song_info_id, count(*) filter (where song_review_option_id = 1), count(*) filter (where song_review_option_id = 2)
		from song_review where song_info_id = any($1) and deleted_at is null group by 1`,
		[]any{ids}, func() []any { return []any{&id, &e, &h} }, func() { p[id].EasyReviews, p[id].HardReviews = e, h }); err != nil {
		return err
	}
	for id, c := range p {
		c.CondMatched, c.CondTotal = condCounts(q, *c, countries[id])
		// hard conditions only: tags, vocal and difficulty are soft
		hm, ht := condCounts(Query{Artists: q.Artists, Gender: q.Gender, YearFrom: q.YearFrom, YearTo: q.YearTo, Genres: q.Genres,
			WantMR: q.WantMR, WantLive: q.WantLive, Country: q.Country}, *c, countries[id])
		c.HardMiss = hm < ht
	}
	if !u.anonymous() { // the peer group needs gender and birth year; the personal vector below does not
		if err := scan(ctx, db, `select song_info_id, sum(action_score) from member_action where song_info_id = any($1) and deleted_at is null and created_at >= $2
		and gender = $3 and birthyear between $4 and $5 group by 1`,
			[]any{ids, since, u.Gender, u.BirthYear - 5, u.BirthYear + 5}, func() []any { return []any{&id, &f} }, func() { p[id].GroupActions = f }); err != nil {
			return err
		}
	}
	if pv == nil {
		return nil
	}
	return scan(ctx, db, `select song_info_id, 1 - (embedding <=> $2::vector) from song_embedding where song_info_id = any($1)`,
		[]any{ids, VectorLiteral(pv)}, func() []any { return []any{&id, &f} }, func() { p[id].PersonalSim = f })
}

// personalVector is the action-score weighted mean of the member's embedded songs (latest 100 actions), unit length; nil under 3 songs.
func personalVector(ctx context.Context, db *sql.DB, u User) ([]float32, error) {
	if u.MemberID <= 0 {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `select e.embedding::text, a.w from (select song_info_id, sum(action_score) w from
		(select song_info_id, action_score from member_action where member_id = $1 and deleted_at is null and action_type <> 'UNKNOWN' order by created_at desc limit 100) x group by 1) a
		join song_embedding e using (song_info_id)`, u.MemberID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sum, n := make([]float64, embedDim), 0
	for rows.Next() {
		var txt string
		var w float64
		if err := rows.Scan(&txt, &w); err != nil {
			return nil, err
		}
		for i, s := range strings.Split(strings.Trim(txt, "[]"), ",") {
			if x, err := strconv.ParseFloat(s, 64); err == nil && i < embedDim {
				sum[i] += w * x
			}
		}
		n++
	}
	if err := rows.Err(); err != nil || n < 3 {
		return nil, err
	}
	var norm float64
	for _, x := range sum {
		norm += x * x
	}
	if norm == 0 {
		return nil, nil
	}
	out := make([]float32, embedDim)
	for i, x := range sum {
		out[i] = float32(x / math.Sqrt(norm))
	}
	return out, nil
}

var genderName = map[string]string{"male": "남성", "female": "여성", "mixed": "혼성"}

// The three checks below are shared by condCounts and reasons so labels cannot claim more than the score counted.
// stated reports whether the query names the condition at all.

func genderCheck(q Query, c Candidate) (stated, ok bool) {
	g := genderName[q.Gender]
	return g != "", c.Gender == g
}

func yearCheck(q Query, c Candidate) (stated, ok bool) {
	return q.YearFrom != 0 || q.YearTo != 0,
		c.Year != 0 && (q.YearFrom == 0 || c.Year >= q.YearFrom) && (q.YearTo == 0 || c.Year <= q.YearTo)
}

// genreCheck returns the first part of the candidate's (possibly comma-joined) genre that the query names.
func genreCheck(q Query, c Candidate) (stated bool, hit string) {
	for _, g := range strings.Split(c.Genre, ",") {
		if g = strings.TrimSpace(g); slices.Contains(q.Genres, g) {
			return len(q.Genres) > 0, g
		}
	}
	return len(q.Genres) > 0, ""
}

// condCounts counts every stated condition (hard and soft) and how many the candidate meets.
func condCounts(q Query, c Candidate, country string) (matched, total int) {
	chk := func(ok bool) {
		total++
		if ok {
			matched++
		}
	}
	if len(q.Artists) > 0 {
		chk(slices.Contains(q.Artists, c.Artist))
	}
	if st, ok := genderCheck(q, c); st {
		chk(ok)
	}
	if st, ok := yearCheck(q, c); st {
		chk(ok)
	}
	if st, hit := genreCheck(q, c); st {
		chk(hit != "")
	}
	if q.WantMR {
		chk(c.IsMR)
	}
	if q.WantLive {
		chk(c.IsLive)
	}
	if q.Country != "" {
		chk(country == q.Country)
	}
	for _, t := range q.Tags {
		if slices.Contains(Tags, t) {
			chk(slices.Contains(c.Tags, t))
		}
	}
	if q.Vocal == "high" || q.Vocal == "low" {
		chk(slices.Contains(c.Tags, q.Vocal))
	}
	if n := c.EasyReviews + c.HardReviews; q.Difficulty != "" {
		r := c.EasyReviews
		if q.Difficulty == "hard" {
			r = c.HardReviews
		}
		chk(n >= 3 && float64(r)/float64(n) >= 0.6)
	}
	return
}

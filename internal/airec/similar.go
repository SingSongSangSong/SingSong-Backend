package airec

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SimilarToSet picks n songs like the seed set (explore "next", keep-list rows): nearest to the seeds' mean embedding,
// topped up by the seeds' most common genre/tag/gender, then by popular songs.
// Seeds, exclude and other numbers of a seed are never returned.
func SimilarToSet(ctx context.Context, d Deps, u User, seeds, exclude []int64, n int) ([]Scored, error) {
	// The member's sing gender (chosen, else account gender) filters every song, like RecommendTags.
	var pref Pref
	if u.MemberID > 0 {
		var err error
		if pref, _, err = LoadPref(ctx, d.DB, u.MemberID); err != nil {
			return nil, err
		}
	}
	sg := pref.EffectiveSingGender(u.Gender)
	skip := map[string]bool{}
	p := pool{}
	fills := []Query{{}} // popular order; with seeds the seeds' own conditions come first
	if len(seeds) > 0 {
		prof, genders := map[string]int{}, map[string]int{}
		var title, artist, genre, gender, tagList string
		if err := scan(ctx, d.DB, `select s.song_name, s.artist_name, coalesce(s.genre,''), coalesce(s.artist_gender,''), `+tagSelect()+`
			from song_info s where s.song_info_id = any($1)`, []any{seeds},
			func() []any { return []any{&title, &artist, &genre, &gender, &tagList} }, func() {
				skip[DedupeKey(title, artist)] = true
				AddProfile(prof, genre, tagList)
				genders[gender]++
			}); err != nil {
			return nil, err
		}
		genres, tags := map[string]int{}, map[string]int{}
		for k, c := range prof {
			if name, ok := strings.CutPrefix(k, "g:"); ok {
				genres[name] = c
			} else {
				tags[strings.TrimPrefix(k, "t:")] = c
			}
		}
		var q Query
		if g := mostCommon(genres); g != "" {
			q.Genres = []string{g}
		}
		if t := mostCommon(tags); t != "" {
			q.Tags = []string{t}
		}
		q.Gender = map[string]string{"남성": "male", "여성": "female"}[mostCommon(genders)]
		fills = append([]Query{q}, fills...)

		var id int64
		var sim float64
		// The mean vector is a scalar subquery so the order-by can use the HNSW index; exists() skips seeds without embeddings.
		const setVec = `(select avg(embedding) from song_embedding where song_info_id = any($3))`
		if err := scan(ctx, d.DB, `select s.song_info_id, 1 - (e.embedding <=> `+setVec+`) from song_embedding e
			join song_info s using (song_info_id)
			where exists (select 1 from song_embedding where song_info_id = any($3)) and s.deleted_at is null`+mrLive+
			` order by e.embedding <=> `+setVec+` limit `+strconv.Itoa(semLimit),
			[]any{false, false, seeds}, func() []any { return []any{&id, &sim} }, func() { p.get(id).Sim = sim }); err != nil {
			return nil, err
		}
	}
	drop := func() {
		for _, id := range append(slices.Clone(seeds), exclude...) {
			delete(p, id)
		}
	}
	drop()

	// Decide on the final list: twins and the per-artist cap can leave it short even with a big pool.
	var q Query // stays empty until the seeds' conditions are added
	for i := 0; ; i++ {
		var out []Scored
		if len(p) > 0 {
			scored, _, err := scorePool(ctx, d, u, q, p)
			if err != nil {
				return nil, err
			}
			scored = slices.DeleteFunc(scored, func(s Scored) bool {
				return skip[DedupeKey(s.Title, s.Artist)] || !SingGenderOK(sg, s.Gender)
			})
			out = Select(scored, n, d.Rand, nil)
		}
		known := 0
		for _, s := range out {
			if Known(s.Candidate) {
				known++
			}
		}
		// lesser-known neighbours stay when no fill is left, or when only the generic popular fill is (it would bring off-genre songs)
		if known >= n || i == len(fills) || i == len(fills)-1 && len(out) >= n {
			return out, nil
		}
		if i == 0 {
			q = fills[0]
		}
		fills[i].SingGender = sg
		if err := addConditionCandidates(ctx, d.DB, p, fills[i]); err != nil {
			return nil, err
		}
		drop()
	}
}

// SimilarToSong lists up to 100 songs like one song, nearest first, the same for every member. The list is cached for
// a day so the pages of one scroll never overlap; without Redis it is just computed again.
func SimilarToSong(ctx context.Context, d Deps, songID int64) ([]int64, error) {
	key := "airec:similar:" + strconv.FormatInt(songID, 10)
	if d.RDB != nil {
		var ids []int64
		if b, err := d.RDB.Get(ctx, key).Bytes(); err == nil && json.Unmarshal(b, &ids) == nil {
			return ids, nil
		}
	}
	ids, err := similarToSong(ctx, d, songID)
	if err != nil {
		return nil, err
	}
	if b, err := json.Marshal(ids); err == nil && d.RDB != nil {
		d.RDB.Set(ctx, key, b, 24*time.Hour)
	}
	return ids, nil
}

// similarToSong: a song without an embedding starts with its artist's 3 best-liked songs and goes by the artist's songs.
// With no embedding or genre on any of them there is nothing to go by, and it returns no song rather than random hits.
func similarToSong(ctx context.Context, d Deps, songID int64) ([]int64, error) {
	var title, artist string
	var embedded, basis bool
	err := d.DB.QueryRowContext(ctx, `select s.song_name, s.artist_name, e.song_info_id is not null, coalesce(s.genre,'') <> ''
		from song_info s left join song_embedding e using (song_info_id) where s.song_info_id = $1 and s.deleted_at is null`, songID).
		Scan(&title, &artist, &embedded, &basis)
	if err == sql.ErrNoRows {
		return []int64{}, nil
	} else if err != nil {
		return nil, err
	}
	out, seeds := []int64{}, []int64{songID}
	seen := map[string]bool{DedupeKey(title, artist): true} // other numbers of the same song
	if !embedded {
		var id int64
		var name string
		var ok bool
		if err := scan(ctx, d.DB, `select s.song_info_id, s.song_name, coalesce(s.genre,'') <> '' or e.song_info_id is not null
			from song_info s left join song_embedding e using (song_info_id)
			where s.artist_name = $3 and s.deleted_at is null`+mrLive+`
			order by coalesce(s.melon_likes,0) desc, coalesce(s.tj_score,0) + s.popularity desc, s.song_info_id limit 30`,
			[]any{false, false, artist}, func() []any { return []any{&id, &name, &ok} }, func() {
				if k := DedupeKey(name, artist); !seen[k] {
					seen[k] = true
					seeds = append(seeds, id)
					basis = basis || ok
					if len(out) < 3 {
						out = append(out, id)
					}
				}
			}); err != nil {
			return nil, err
		}
		if !basis {
			return []int64{}, nil
		}
	}
	// Two rounds: asking for 100 at once pulls in genre fill that outranks some of the nearest songs.
	for _, n := range []int{10, 100} {
		songs, err := SimilarToSet(ctx, d, User{}, seeds, out, n-len(out))
		if err != nil {
			return nil, err
		}
		for _, s := range songs {
			if k := DedupeKey(s.Title, s.Artist); !seen[k] {
				seen[k] = true
				out = append(out, s.SongInfoID)
			}
		}
	}
	return out, nil
}

// mostCommon returns the most frequent key, ties broken alphabetically so the result is stable.
func mostCommon(m map[string]int) string {
	best := ""
	for k, c := range m {
		if c > m[best] || c == m[best] && k < best {
			best = k
		}
	}
	return best
}

// Profile counts the songs' genres ("g:"+genre) and tags ("t:"+tag), the same way SimilarToSet counts its seeds.
func Profile(ctx context.Context, db *sql.DB, songIDs []int64) (map[string]int, error) {
	out := map[string]int{}
	var genre, tagList string
	err := scan(ctx, db, `select coalesce(s.genre,''), `+tagSelect()+` from song_info s where s.song_info_id = any($1)`, []any{songIDs},
		func() []any { return []any{&genre, &tagList} }, func() {
			AddProfile(out, genre, tagList)
		})
	return out, err
}

// AddProfile adds one song's comma-separated genres and tags to p; for callers that scan songs themselves.
func AddProfile(p map[string]int, genre, tagList string) {
	for _, g := range strings.Split(genre, ",") {
		if g = strings.TrimSpace(g); g != "" {
			p["g:"+g]++
		}
	}
	for _, t := range strings.Split(tagList, ",") {
		if t != "" && t != "high" && t != "low" {
			p["t:"+t]++
		}
	}
}

// TagSelect exposes the tag column expression (alias s) for those callers.
func TagSelect() string { return tagSelect() }

// Overlap is the sum over keys of min(a[k], b[k]).
func Overlap(a, b map[string]int) int {
	n := 0
	for k, x := range a {
		n += min(x, b[k])
	}
	return n
}

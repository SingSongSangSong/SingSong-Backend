package handler

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"
)

type CardGenre struct {
	Name  string  `json:"name"`
	Ratio float64 `json:"ratio"`
}

type CardSong struct {
	SongID     int64  `json:"songId"`
	SongName   string `json:"songName"`
	SingerName string `json:"singerName"`
	Album      string `json:"album"`
}

type CardStats struct {
	Ready     bool        `json:"ready"`
	Genres    []CardGenre `json:"genres"`
	Artists   []string    `json:"artists"`
	TopSongs  []CardSong  `json:"topSongs"`
	SungCount int         `json:"sungCount"`
	KeptCount int         `json:"keptCount"`
}

const cardMinSongs = 3

type scored struct {
	CardSong
	genre string
	score int
	last  time.Time
}

// cardStats scores the member's sung (x3) and kept (+1) songs, skipping deleted and UNKNOWN ones.
func cardStats(ctx context.Context, db *sql.DB, memberID int64) (CardStats, error) {
	out := CardStats{Genres: []CardGenre{}, Artists: []string{}, TopSongs: []CardSong{}}
	rows, err := db.QueryContext(ctx, `
		with sung as (
			select song_info_id, count(*) n, max(created_at) t from member_action
			where member_id = $1 and action_type = 'SING' and deleted_at is null group by song_info_id),
		kept as (
			select ks.song_info_id, max(ks.created_at) t from keep_song ks
			join keep_list kl on kl.keep_list_id = ks.keep_list_id
			where kl.member_id = $1 and kl.deleted_at is null and ks.deleted_at is null group by ks.song_info_id)
		select s.song_info_id, coalesce(s.song_name,''), coalesce(s.artist_name,''), coalesce(s.album,''), coalesce(s.genre,''),
			coalesce(sung.n,0), kept.song_info_id is not null, coalesce(greatest(sung.t, kept.t), 'epoch')
		from song_info s
		left join sung on sung.song_info_id = s.song_info_id
		left join kept on kept.song_info_id = s.song_info_id
		where s.deleted_at is null and (sung.n is not null or kept.song_info_id is not null)
			and not exists (select 1 from member_action u where u.member_id = $1 and u.song_info_id = s.song_info_id
				and u.action_type = 'UNKNOWN' and u.deleted_at is null)`, memberID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var songs []scored
	for rows.Next() {
		var s scored
		var sung int
		var kept bool
		if err := rows.Scan(&s.SongID, &s.SongName, &s.SingerName, &s.Album, &s.genre, &sung, &kept, &s.last); err != nil {
			return out, err
		}
		s.score = sung * 3
		if sung > 0 {
			out.SungCount++
		}
		if kept {
			s.score++
			out.KeptCount++
		}
		songs = append(songs, s)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(songs) < cardMinSongs {
		out.SungCount, out.KeptCount = 0, 0
		return out, nil
	}
	out.Ready = true

	sort.Slice(songs, func(i, j int) bool {
		if songs[i].score != songs[j].score {
			return songs[i].score > songs[j].score
		}
		if !songs[i].last.Equal(songs[j].last) {
			return songs[i].last.After(songs[j].last)
		}
		return songs[i].SongID < songs[j].SongID
	})
	genreScore, artistScore := map[string]int{}, map[string]int{}
	for i, s := range songs {
		if i < 3 {
			out.TopSongs = append(out.TopSongs, s.CardSong)
		}
		if s.SingerName != "" {
			artistScore[s.SingerName] += s.score
		}
		for _, g := range strings.Split(s.genre, ",") {
			if g = strings.TrimSpace(g); g != "" {
				genreScore[g] += s.score
			}
		}
	}
	out.Artists = topNames(artistScore, 3)
	names := topNames(genreScore, 3)
	total := 0
	for _, n := range names {
		total += genreScore[n]
	}
	if total == 0 {
		return out, nil
	}
	// largest-remainder rounding so the shown percents add up to exactly 100
	pct, rem, left := make([]int, len(names)), make([]int, len(names)), 100
	for i, n := range names {
		pct[i], rem[i] = genreScore[n]*100/total, genreScore[n]*100%total
		left -= pct[i]
	}
	order := make([]int, len(names))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return rem[order[a]] > rem[order[b]] })
	for _, i := range order[:left] {
		pct[i]++
	}
	for i, n := range names {
		out.Genres = append(out.Genres, CardGenre{Name: n, Ratio: float64(pct[i]) / 100})
	}
	return out, nil
}

// topNames returns up to n keys by score desc, ties by name asc.
func topNames(m map[string]int, n int) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if m[names[i]] != m[names[j]] {
			return m[names[i]] > m[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) > n {
		names = names[:n]
	}
	return names
}

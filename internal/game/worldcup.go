package game

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand"
	"slices"

	"SingSong-Server/internal/airec"
)

const (
	ArtistTheme = "artist"
	EntryCount  = 16
	poolSize    = 64 // 상위 64에서 무작위로 16
	tagScan     = 300
)

var (
	ErrUnknownTheme = errors.New("unknown worldcup theme")
	ErrTooFew       = errors.New("not enough entries for this theme")
)

type Theme struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Cover string `json:"cover"`
}

type Entry struct {
	Key        string `json:"key"`
	SongID     int64  `json:"songId"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album"`
	SongNumber int    `json:"songNumber"`
}

type WinnerRow struct {
	Entry
	Wins int `json:"wins"`
}

// ThemeName: 주제 키의 화면 이름. 모르는 키면 false.
func ThemeName(theme string) (string, bool) {
	if theme == ArtistTheme {
		return "가수 월드컵", true
	}
	if l, ok := airec.TagLabel[theme]; ok && slices.Contains(airec.Tags, theme) {
		return l + " 월드컵", true
	}
	return "", false
}

// Themes: 가수 먼저, 그다음 airec.Tags 순서. 참가자가 16 미만인 주제는 뺀다.
func Themes(ctx context.Context, db *sql.DB) ([]Theme, error) {
	out := []Theme{}
	used := map[string]bool{} // a hit song tops many themes; skip albums an earlier theme already shows
	for _, key := range append([]string{ArtistTheme}, airec.Tags...) {
		pool, err := themePool(ctx, db, key)
		if err != nil {
			return nil, err
		}
		if len(pool) < EntryCount {
			continue
		}
		name, _ := ThemeName(key)
		cover := pool[0].Album
		for _, e := range pool {
			if !used[e.Album] {
				cover = e.Album
				break
			}
		}
		used[cover] = true
		out = append(out, Theme{Key: key, Name: name, Cover: cover})
	}
	return out, nil
}

// DrawEntries: 주제의 상위 후보에서 무작위 16개.
func DrawEntries(ctx context.Context, db *sql.DB, theme string, rnd *rand.Rand) ([]Entry, error) {
	pool, err := themePool(ctx, db, theme)
	if err != nil {
		return nil, err
	}
	if len(pool) < EntryCount {
		return nil, ErrTooFew
	}
	out := make([]Entry, EntryCount)
	for i, j := range rnd.Perm(len(pool))[:EntryCount] {
		out[i] = pool[j]
	}
	return out, nil
}

// themePool: 인기순 후보(최대 64). 모르는 주제는 ErrUnknownTheme.
func themePool(ctx context.Context, db *sql.DB, theme string) ([]Entry, error) {
	if theme == ArtistTheme {
		return artistPool(ctx, db)
	}
	if !slices.Contains(airec.Tags, theme) { // 열 이름은 airec.Tags에 있는 값만 SQL에 넣는다.
		return nil, ErrUnknownTheme
	}
	rows, err := db.QueryContext(ctx, `select song_info_id, song_name, artist_name, album, song_number from song_info
		where deleted_at is null and album like 'http%' and `+theme+` is true
		order by (coalesce(is_mr,false) or coalesce(is_live,false)), melon_likes desc nulls last, song_info_id limit $1`, tagScan)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen, perArtist := map[string]bool{}, map[string]int{}
	var pool []Entry
	for rows.Next() && len(pool) < poolSize {
		var e Entry
		if err := rows.Scan(&e.SongID, &e.Title, &e.Artist, &e.Album, &e.SongNumber); err != nil {
			return nil, err
		}
		e.Key = airec.DedupeKey(e.Title, e.Artist)
		if seen[e.Key] || perArtist[e.Artist] >= 2 {
			continue
		}
		seen[e.Key] = true
		perArtist[e.Artist]++
		pool = append(pool, e)
	}
	return pool, rows.Err()
}

// artistPool: 혼자 부른 가수 중 melon_likes 합 상위 64명, 카드는 그 가수의 대표곡.
func artistPool(ctx context.Context, db *sql.DB) ([]Entry, error) {
	rows, err := db.QueryContext(ctx, `with top as (
			select artist_name, sum(melon_likes) likes from song_info
			where deleted_at is null and album like 'http%' and artist_name !~ '[(,&]' and artist_name !~* 'feat'
			group by artist_name order by likes desc nulls last, artist_name limit $1)
		select r.song_info_id, r.song_name, r.artist_name, r.album, r.song_number from top t
		join lateral (select * from song_info s where s.artist_name = t.artist_name and s.deleted_at is null and s.album like 'http%'
			order by (coalesce(s.is_mr,false) or coalesce(s.is_live,false)), s.melon_likes desc nulls last, s.song_info_id limit 1) r on true
		order by t.likes desc nulls last, t.artist_name`, poolSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pool []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.SongID, &e.Title, &e.Artist, &e.Album, &e.SongNumber); err != nil {
			return nil, err
		}
		e.Key = e.Artist
		pool = append(pool, e)
	}
	return pool, rows.Err()
}

// WinnerOf: winners는 판마다의 승자 번호(1라운드 i번째 판은 2i·2i+1, 다음 라운드는 앞 라운드 승자 둘씩).
// 개수·대진이 맞으면 우승자 번호와 true.
func WinnerOf(entries int, winners []int) (int, bool) {
	if entries < 2 || entries&(entries-1) != 0 || len(winners) != entries-1 {
		return 0, false
	}
	cur := make([]int, entries)
	for i := range cur {
		cur[i] = i
	}
	for at := 0; len(cur) > 1; {
		next := make([]int, len(cur)/2)
		for i := range next {
			w := winners[at]
			at++
			if w != cur[2*i] && w != cur[2*i+1] {
				return 0, false
			}
			next[i] = w
		}
		cur = next
	}
	return cur[0], true
}

// 회원·주제당 가장 최근에 끝낸 판만 센다.
const latestPlays = `with latest as (select distinct on (member_id) entries, winner_key from worldcup_play
	where theme = $1 and finished_at is not null order by member_id, finished_at desc, worldcup_play_id desc)`

// WinStats: 이 키의 우승률(우승 ÷ 참가)과 우승 수.
func WinStats(ctx context.Context, db *sql.DB, theme, key string) (rate float64, wins int, err error) {
	var played int
	err = db.QueryRowContext(ctx, latestPlays+`
		select count(*) filter (where winner_key = $2),
			count(*) filter (where entries @> jsonb_build_array(jsonb_build_object('key', $2::text))) from latest`, theme, key).Scan(&wins, &played)
	if err != nil || played == 0 {
		return 0, wins, err
	}
	return float64(wins) / float64(played), wins, nil
}

// TopWinners: 이 주제에서 우승을 많이 한 순.
func TopWinners(ctx context.Context, db *sql.DB, theme string, limit int) ([]WinnerRow, error) {
	rows, err := db.QueryContext(ctx, latestPlays+`
		select (array_agg(e.value))[1], count(*) wins from latest l
		cross join lateral jsonb_array_elements(l.entries) e
		where e.value->>'key' = l.winner_key
		group by l.winner_key order by wins desc, l.winner_key limit $2`, theme, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WinnerRow{}
	for rows.Next() {
		var b []byte
		var r WinnerRow
		if err := rows.Scan(&b, &r.Wins); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &r.Entry); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

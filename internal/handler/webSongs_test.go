package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"

	"github.com/getsentry/sentry-go"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addNamedSong(t *testing.T, db *sql.DB, name, artist string, number, likes int) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, song_number, melon_likes) values ($1,$2,$3,$4) returning song_info_id`,
		name, artist, number, likes).Scan(&id))
	return id
}

func deadRedis(t *testing.T) *redis.Client {
	rdb := redis.NewClient(&redis.Options{Addr: "localhost:1", MaxRetries: -1})
	t.Cleanup(func() { rdb.Close() })
	return rdb
}

func countRows(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from `+q, args...).Scan(&n))
	return n
}

func songNames(songs []webSong) []string {
	names := []string{}
	for _, s := range songs {
		names = append(names, fmt.Sprintf("%d %s", s.SongNumber, s.SongName))
	}
	return names
}

func TestCleanName(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{" 민수 ", "민수", true},
		{"   ", "", true},
		{"가나다라마바사아", "가나다라마바사아", true},
		{"가나다라마바사아자", "", false},
		{"a\u202eb\n", "ab", true},
		{"👨‍👩‍👧", "👨‍👩‍👧", true},
		{"\u3164\u3164", "", true}, // 투명 닉네임
		{"\u200d", "", true},
		{"\u2800\uffa0\u115f\u1160", "", true},
	} {
		got, ok := cleanName(tc.in)
		assert.Equal(t, tc.ok, ok, "%q", tc.in)
		assert.Equal(t, tc.want, got, "%q", tc.in)
	}
}

func TestWebSongs(t *testing.T) {
	db, rdb, ctx := pkg.NewTestPG(t), pkg.NewTestRedis(t), t.Context()
	at := time.Date(2026, 12, 22, 21, 0, 0, 0, konoKST)
	addNamedSong(t, db, "멜론2위", "가수", 1, 200)
	addNamedSong(t, db, "멜론1위", "가수", 2, 300)
	gone := addNamedSong(t, db, "지운 곡", "가수", 3, 900)
	addNamedSong(t, db, "좋은 날", "아이유", 4, 0)
	addNamedSong(t, db, "좋은 날(MR)", "아이유", 5, 0)
	addNamedSong(t, db, "아이유 메들리", "합창단", 6, 0)
	goneIU := addNamedSong(t, db, "사라진 노래", "아이유", 7, 0)
	_, err := db.Exec(`update song_info set deleted_at = now() where song_info_id in ($1, $2)`, gone, goneIU)
	require.NoError(t, err)

	find := func(q string) []string {
		songs, err := findWebSongs(ctx, db, q)
		require.NoError(t, err)
		return songNames(songs)
	}
	popular := func(rdb *redis.Client) []string {
		songs, err := popularWebSongs(ctx, db, rdb, at)
		require.NoError(t, err)
		return songNames(songs)
	}
	assert.Equal(t, []string{"6 아이유 메들리", "4 좋은 날"}, find("아이유"))
	assert.Equal(t, []string{"4 좋은 날"}, find("좋은 날"))
	assert.Equal(t, []string{"2 멜론1위", "1 멜론2위"}, popular(rdb)[:2])
	assert.Equal(t, []string{"2 멜론1위", "1 멜론2위"}, popular(deadRedis(t))[:2])

	chart, want := []V2RedisChartResponse{}, []string{}
	for i := 1; i <= 25; i++ {
		chart = append(chart, V2RedisChartResponse{Ranking: i, SongInfoId: 100 + i, SongNumber: 500 + i, SongName: fmt.Sprintf("차트%d", i), ArtistName: "가수"})
		if i <= 20 {
			want = append(want, fmt.Sprintf("%d 차트%d", 500+i, i))
		}
	}
	raw, _ := json.Marshal(chart)
	require.NoError(t, rdb.Set(ctx, "2026-12-22-21-Hot_Trend_MIXED_ALL", raw, 0).Err())
	assert.Equal(t, want, popular(rdb))
}

func TestStoreURL(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) KAKAOTALK": "https://apps.apple.com/app/id6847138552",
		"Mozilla/5.0 (Linux; Android 16; SM-S931N) Instagram":              "https://play.google.com/store/apps/details?id=com.singsongsangsong_frontend",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)":                  "https://linktr.ee/singsong7",
	} {
		assert.Equal(t, want, storeURL(ua))
	}
}

type sentEvents struct{ n int }

func (s *sentEvents) Flush(time.Duration) bool       { return true }
func (s *sentEvents) Configure(sentry.ClientOptions) {}
func (s *sentEvents) SendEvent(*sentry.Event)        { s.n++ }

// 검색 도중 화면을 닫으면 요청이 취소된다. 오류가 아니므로 기록하지 않는다.
func TestWebFailSkipsCancelled(t *testing.T) {
	sent := &sentEvents{}
	client, err := sentry.NewClient(sentry.ClientOptions{Dsn: "https://key@example.invalid/1", Transport: sent})
	require.NoError(t, err)
	for i, want := range []int{1, 1} {
		c, rec := pkg.NewTestGinContext("POST", "/", "")
		c.Set("sentry", sentry.NewHub(client, sentry.NewScope()))
		if i == 1 {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			c.Request = c.Request.WithContext(ctx)
		}
		webFail(c, errors.New("boom"))
		assert.Equal(t, want, sent.n, i)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	}
}

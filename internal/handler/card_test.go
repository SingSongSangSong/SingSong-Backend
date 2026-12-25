package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var cardSeq int

func addCardSong(t *testing.T, db *sql.DB, artist, genre string) int64 {
	t.Helper()
	cardSeq++
	var id int64
	require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, genre, album, song_number) values ($1,$2,$3,'앨범',$4) returning song_info_id`,
		fmt.Sprintf("카드곡%d", cardSeq), artist, genre, 800000+cardSeq).Scan(&id))
	return id
}

// seedCard: A sung twice (ballad, X), B kept only (dance, Y), C kept in two lists ("발라드, R&B", X).
func seedCard(t *testing.T, db *sql.DB) (m, a, b, c int64) {
	m = addQuizMember(t, db, "card@test.com")
	a = addCardSong(t, db, "X", "발라드")
	b = addCardSong(t, db, "Y", "댄스")
	c = addCardSong(t, db, "X", "발라드, R&B")
	addAction(t, db, m, a, "SING")
	addAction(t, db, m, a, "SING")
	l1, l2 := addKeepList(t, db, m, "1"), addKeepList(t, db, m, "2")
	addKeepSongRow(t, db, l1, b)
	addKeepSongRow(t, db, l1, c)
	addKeepSongRow(t, db, l2, c)
	return
}

func TestCardStatsScoring(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, a, _, _ := seedCard(t, db)
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.True(t, s.Ready)
	require.Len(t, s.TopSongs, 3)
	assert.Equal(t, a, s.TopSongs[0].SongID)
	assert.Equal(t, "앨범", s.TopSongs[0].Album)
	assert.Equal(t, []string{"X", "Y"}, s.Artists) // X = 6+1, Y = 1
	assert.Equal(t, 1, s.SungCount)
	assert.Equal(t, 2, s.KeptCount)
}

// 모두 한 번씩 불렀으면 자주 고른 가수는 대표곡 순서를 따라야 한다(이름순 X).
func TestCardStatsArtistTiesFollowTopSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addQuizMember(t, db, "card-tie@test.com")
	for _, artist := range []string{"정승환", "윤하", "이승기", "야다"} {
		addAction(t, db, m, addCardSong(t, db, artist, "발라드"), "SING")
	}
	_, err := db.Exec(`update member_action set created_at = '2026-12-01' where member_id = $1`, m)
	require.NoError(t, err)
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	require.Len(t, s.TopSongs, 3)
	got := []string{}
	for _, song := range s.TopSongs {
		got = append(got, song.SingerName)
	}
	assert.Equal(t, got, s.Artists)
}

func TestCardStatsGenreRatios(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, _, _, _ := seedCard(t, db)
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.Equal(t, []CardGenre{{"발라드", 0.78}, {"R&B", 0.11}, {"댄스", 0.11}}, s.Genres)
}

func TestCardStatsExcludesUnknownAndDeleted(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addQuizMember(t, db, "card2@test.com")
	unk := addCardSong(t, db, "X", "발라드")
	del := addCardSong(t, db, "X", "발라드")
	gone := addCardSong(t, db, "X", "발라드")
	for _, id := range []int64{unk, del, gone} {
		addAction(t, db, m, id, "SING")
	}
	addAction(t, db, m, unk, "UNKNOWN")
	_, err := db.Exec(`update song_info set deleted_at = now() where song_info_id = $1`, del)
	require.NoError(t, err)
	_, err = db.Exec(`update member_action set deleted_at = now() where song_info_id = $1`, gone)
	require.NoError(t, err)
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.False(t, s.Ready)
	assert.NotNil(t, s.Genres)
	assert.NotNil(t, s.Artists)
	assert.NotNil(t, s.TopSongs)
	assert.Len(t, s.Genres, 0)
	assert.Len(t, s.Artists, 0)
	assert.Len(t, s.TopSongs, 0)
	assert.Equal(t, 0, s.SungCount+s.KeptCount)
}

func TestCardStatsFewSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addQuizMember(t, db, "card3@test.com")
	addAction(t, db, m, addCardSong(t, db, "X", "발라드"), "SING")
	addAction(t, db, m, addCardSong(t, db, "X", "발라드"), "SING")
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.False(t, s.Ready)
}

func TestCardStatsEmptyGenresHidden(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addQuizMember(t, db, "card4@test.com")
	for i := 0; i < 3; i++ {
		addAction(t, db, m, addCardSong(t, db, "X", ""), "SING")
	}
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.True(t, s.Ready)
	assert.NotNil(t, s.Genres)
	assert.Len(t, s.Genres, 0)
}

// fakeCardGemini counts calls and records the request bodies; reply is the model's JSON text.
type fakeCardGemini struct {
	calls  atomic.Int32
	bodies []string
}

func newCardGemini(t *testing.T, status int, reply string, delay time.Duration) (*airec.Gemini, *fakeCardGemini) {
	f := &fakeCardGemini{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		f.bodies = append(f.bodies, string(b))
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		if status != 200 {
			w.WriteHeader(status)
			return
		}
		out, _ := json.Marshal(map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": reply}}}}}})
		w.Write(out)
	}))
	t.Cleanup(srv.Close)
	return &airec.Gemini{Key: "k", BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}, f
}

const cardGoodReply = `{"nickname":"새벽 감성 발라더","oneLine":"조용히 시작해서 3절에 터지는 타입"}`

var cardNow = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) }

func callCard(t *testing.T, db *sql.DB, rdb *redis.Client, gem *airec.Gemini, m int64) (int, MyCardResponse) {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/api/v1/me/card", "")
	memberCtx(m)(c)
	MyCard(db, rdb, gem, cardNow)(c)
	var out struct{ Data MyCardResponse }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return rec.Code, out.Data
}

func TestMyCardGuest401(t *testing.T) {
	c, rec := pkg.NewTestGinContext("GET", "/api/v1/me/card", "")
	memberCtx(0)(c)
	MyCard(nil, nil, nil, cardNow)(c)
	assert.Equal(t, 401, rec.Code)
}

func TestMyCardNotReady(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m := addQuizMember(t, db, "few@test.com")
	addAction(t, db, m, addCardSong(t, db, "X", "발라드"), "SING")
	addAction(t, db, m, addCardSong(t, db, "X", "발라드"), "SING")
	gem, f := newCardGemini(t, 200, cardGoodReply, 0)
	code, r := callCard(t, db, rdb, gem, m)
	assert.Equal(t, 200, code)
	assert.False(t, r.Ready)
	assert.Equal(t, "", r.Nickname)
	assert.Zero(t, f.calls.Load())
}

func TestMyCardUsesGemini(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m, _, _, _ := seedCard(t, db)
	gem, f := newCardGemini(t, 200, cardGoodReply, 0)
	code, r := callCard(t, db, rdb, gem, m)
	assert.Equal(t, 200, code)
	assert.True(t, r.Ready)
	assert.Equal(t, "새벽 감성 발라더", r.Nickname)
	assert.Equal(t, "조용히 시작해서 3절에 터지는 타입", r.OneLine)
	require.Len(t, f.bodies, 1)
	assert.NotContains(t, f.bodies[0], "card@test.com")
	assert.Contains(t, f.bodies[0], "발라드")
}

func TestMyCardCacheHit(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m, _, _, _ := seedCard(t, db)
	gem, f := newCardGemini(t, 200, cardGoodReply, 0)
	callCard(t, db, rdb, gem, m)
	_, r := callCard(t, db, rdb, gem, m)
	assert.Equal(t, int32(1), f.calls.Load())
	assert.Equal(t, "새벽 감성 발라더", r.Nickname)
}

func TestMyCardDailyLimit(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m, _, _, _ := seedCard(t, db)
	gem, f := newCardGemini(t, 200, cardGoodReply, 0)
	callCard(t, db, rdb, gem, m)
	addAction(t, db, m, addCardSong(t, db, "Z", "록"), "SING") // changes the hash
	_, r := callCard(t, db, rdb, gem, m)
	assert.Equal(t, int32(1), f.calls.Load())
	assert.Equal(t, "새벽 감성 발라더", r.Nickname)
	assert.Equal(t, "조용히 시작해서 3절에 터지는 타입", r.OneLine)
}

func TestMyCardGeminiBadOutput(t *testing.T) {
	old := cardAITimeout
	cardAITimeout = 50 * time.Millisecond
	t.Cleanup(func() { cardAITimeout = old })
	cases := []struct {
		name   string
		status int
		reply  string
		delay  time.Duration
	}{
		{"13 rune nickname", 200, `{"nickname":"` + strings.Repeat("가", 13) + `","oneLine":"ok"}`, 0},
		{"41 rune oneLine", 200, `{"nickname":"별명","oneLine":"` + strings.Repeat("가", 41) + `"}`, 0},
		{"broken json", 200, `{"nickname":`, 0},
		{"empty", 200, ``, 0},
		{"http 500", 500, ``, 0},
		{"timeout", 200, cardGoodReply, 500 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
			m, _, _, _ := seedCard(t, db)
			gem, _ := newCardGemini(t, tc.status, tc.reply, tc.delay)
			code, r := callCard(t, db, rdb, gem, m)
			wantN, wantO := ruleNickname(r.CardStats)
			assert.Equal(t, 200, code)
			assert.Equal(t, wantN, r.Nickname)
			assert.Equal(t, wantO, r.OneLine)
			assert.Equal(t, "감성 발라더", r.Nickname)
		})
	}
}

func TestMyCardNilGemini(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m, _, _, _ := seedCard(t, db)
	code, r := callCard(t, db, rdb, nil, m)
	assert.Equal(t, 200, code)
	assert.Equal(t, "감성 발라더", r.Nickname)
}

func TestMyCardRedisDown(t *testing.T) {
	db := pkg.NewTestPG(t)
	pkg.NewTestRedis(t) // skips without TEST_REDIS_ADDR
	dead := redis.NewClient(&redis.Options{Addr: os.Getenv("TEST_REDIS_ADDR")})
	dead.Close()
	m, _, _, _ := seedCard(t, db)
	gem, f := newCardGemini(t, 200, cardGoodReply, 0)
	code, r := callCard(t, db, dead, gem, m)
	assert.Equal(t, 200, code)
	assert.Equal(t, "감성 발라더", r.Nickname)
	assert.Zero(t, f.calls.Load())
}

func TestRuleNickname(t *testing.T) {
	cases := []struct {
		genre, artist, wantN, wantO string
	}{
		{"발라드", "아이유", "감성 발라더", "아이유를 자주 부르는 사람"},
		{"댄스", "", "분위기 메이커", "뭐든 잘 부르는 사람"},
		{"클래식", "X", "노래방 만능캐", "X를 자주 부르는 사람"},
		{"발라드", "성시경", "감성 발라더", "성시경을 자주 부르는 사람"},
		{"발라드", "IU", "감성 발라더", "IU를 자주 부르는 사람"},
		{"R&B/Soul", "아이유", "그루브 장인", "아이유를 자주 부르는 사람"},
		{"성인가요/트로트", "아이유", "흥 부자", "아이유를 자주 부르는 사람"},
		{"인디음악", "아이유", "숨은 명곡 수집가", "아이유를 자주 부르는 사람"},
	}
	for _, tc := range cases {
		s := CardStats{Genres: []CardGenre{{tc.genre, 1}}}
		if tc.artist != "" {
			s.Artists = []string{tc.artist}
		}
		n, o := ruleNickname(s)
		assert.Equal(t, tc.wantN, n)
		assert.Equal(t, tc.wantO, o)
	}
	n, _ := ruleNickname(CardStats{})
	assert.Equal(t, "노래방 만능캐", n)
}

func TestMyCardFailedAICallsOncePerDay(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m, _, _, _ := seedCard(t, db)
	gem, f := newCardGemini(t, 500, ``, 0)
	for i := 0; i < 2; i++ {
		code, r := callCard(t, db, rdb, gem, m)
		assert.Equal(t, 200, code)
		assert.Equal(t, "감성 발라더", r.Nickname)
	}
	assert.Equal(t, int32(1), f.calls.Load())
}

func TestMyCardLang(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m, _, _, _ := seedCard(t, db)
	call := func(gem *airec.Gemini, query string) MyCardResponse {
		t.Helper()
		c, rec := pkg.NewTestGinContext("GET", "/api/v1/me/card"+query, "")
		memberCtx(m)(c)
		MyCard(db, rdb, gem, cardNow)(c)
		var out struct{ Data MyCardResponse }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return out.Data
	}
	ko, koCalls := newCardGemini(t, 200, cardGoodReply, 0)
	long := `{"nickname":"` + strings.Repeat("a", 24) + `","oneLine":"` + strings.Repeat("b", 70) + `"}`
	th, thCalls := newCardGemini(t, 200, long, 0)
	assert.Equal(t, "새벽 감성 발라더", call(ko, "").Nickname)
	assert.Equal(t, strings.Repeat("a", 24), call(th, "?lang=th").Nickname, "the Korean card of the same day does not get in the way")
	assert.Equal(t, strings.Repeat("a", 24), call(th, "?lang=th").Nickname)
	assert.Equal(t, "새벽 감성 발라더", call(ko, "?lang=ko").Nickname)
	assert.Equal(t, [2]int32{1, 1}, [2]int32{koCalls.calls.Load(), thCalls.calls.Load()})
	assert.Contains(t, thCalls.bodies[0], "Thai")
	assert.Contains(t, koCalls.bodies[0], "한국어로")
	require.Positive(t, rdb.Exists(t.Context(), fmt.Sprintf("card:%d:last", m)).Val(), "the Korean keys stay as they were")

	over, _ := newCardGemini(t, 200, `{"nickname":"`+strings.Repeat("a", 25)+`","oneLine":"b"}`, 0)
	assert.Equal(t, "감성 발라더", call(over, "?lang=vi").Nickname, "the app translates the rule name")
}

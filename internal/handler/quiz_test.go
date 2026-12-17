package handler

import (
	"SingSong-Server/internal/game"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedQuizSongs(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		_, err := db.Exec(`insert into song_info (song_name, artist_name, album, year, lyrics_summary, melon_likes, genre, song_number)
			values ($1,$2,$3,$4,'설명 첫 문장. 둘째 문장. 셋째 문장.',$5,'발라드',$6)`,
			fmt.Sprintf("곡%d", i), fmt.Sprintf("가수%d", i), fmt.Sprintf("http://img/%d", i), 2000+i%20, 10000-i, 1000+i)
		require.NoError(t, err)
	}
}

func addQuizMember(t *testing.T, db *sql.DB, name string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, nickname) values ($1, 'kakao', $1) returning member_id`, name).Scan(&id))
	return id
}

type quizEnv struct {
	t   *testing.T
	db  *sql.DB
	now time.Time
}

func (e *quizEnv) clock() time.Time { return e.now }

func (e *quizEnv) call(h func(*sql.DB, func() time.Time) gin.HandlerFunc, member int64, method, no, body string) (int, map[string]any, string) {
	c, rec := pkg.NewTestGinContext(method, "/quiz", body)
	c.Set("memberId", member)
	if no != "" {
		c.Params = gin.Params{{Key: "no", Value: no}}
	}
	h(e.db, e.clock)(c)
	var out struct{ Data map[string]any }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Data, rec.Body.String()
}

func (e *quizEnv) open(m int64, no int) (int, map[string]any, string) {
	return e.call(QuizOpen, m, "POST", strconv.Itoa(no), "")
}

func (e *quizEnv) answer(m int64, no, choice int) (int, map[string]any) {
	code, d, _ := e.call(QuizAnswer, m, "POST", strconv.Itoa(no), fmt.Sprintf(`{"choice":%d}`, choice))
	return code, d
}

func TestQuizFlow(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedQuizSongs(t, db, 40)
	e := &quizEnv{t: t, db: db, now: time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)} // KST 12:00
	date := game.KSTDate(e.now)
	qs, err := game.EnsureQuiz(t.Context(), db, date, rand.New(rand.NewSource(1)))
	require.NoError(t, err)
	a, b, c := addQuizMember(t, db, "a"), addQuizMember(t, db, "b"), addQuizMember(t, db, "c")
	adv := func(d time.Duration) { e.now = e.now.Add(d) }

	code, d, _ := e.call(QuizToday, a, "GET", "", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, float64(0), d["opened"])
	assert.Equal(t, false, d["finished"])
	assert.Equal(t, float64(0), d["streak"])

	code, _, _ = e.open(a, 2)
	assert.Equal(t, http.StatusConflict, code)
	code, _, _ = e.open(a, 6)
	assert.Equal(t, http.StatusBadRequest, code)
	code, d, raw := e.open(a, 1)
	require.Equal(t, http.StatusOK, code)
	assert.NotContains(t, raw, `"answer"`)
	assert.Equal(t, float64(5000), d["remainingMs"])

	// 첫 답만 인정.
	adv(time.Second)
	code, d = e.answer(a, 1, qs[0].Answer)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, d["correct"])
	assert.Equal(t, float64(4000), d["remainingMs"])
	assert.Equal(t, float64(1000), d["elapsedMs"])
	adv(time.Second)
	_, d = e.answer(a, 1, (qs[0].Answer+1)%4)
	assert.Equal(t, true, d["correct"])
	assert.Equal(t, float64(4000), d["remainingMs"])
	// 이미 연 문제는 다시 열어도 처음 연 시각 기준.
	_, d, _ = e.open(a, 1)
	assert.Equal(t, float64(3000), d["remainingMs"])
	// 안 연 문제에 답하면 409, 범위 밖 choice는 400.
	code, _ = e.answer(a, 3, 0)
	assert.Equal(t, http.StatusConflict, code)
	code, _ = e.answer(a, 1, 4)
	assert.Equal(t, http.StatusBadRequest, code)

	// 8초 뒤 정답은 오답.
	_, _, _ = e.open(a, 2)
	adv(8 * time.Second)
	_, d = e.answer(a, 2, qs[1].Answer)
	assert.Equal(t, false, d["correct"])
	assert.Equal(t, float64(0), d["remainingMs"])
	assert.Equal(t, float64(qs[1].Answer), d["answer"])

	_, _, _ = e.open(a, 3)
	_, d = e.answer(a, 3, -1)
	assert.Equal(t, false, d["correct"])
	for no := 4; no <= 5; no++ {
		_, _, _ = e.open(a, no)
		adv(time.Second)
		_, d = e.answer(a, no, qs[no-1].Answer)
		assert.Equal(t, true, d["correct"])
	}
	_, d, _ = e.call(QuizToday, a, "GET", "", "")
	assert.Equal(t, true, d["finished"])
	assert.Equal(t, float64(3), d["correct"])
	assert.Equal(t, float64(1), d["streak"])
	assert.Equal(t, float64(1), d["rank"])

	// B 전부 정답.
	for no := 1; no <= 5; no++ {
		_, _, _ = e.open(b, no)
		adv(2 * time.Second)
		_, d = e.answer(b, no, qs[no-1].Answer)
		require.Equal(t, true, d["correct"])
	}
	code, d, _ = e.call(QuizRanking, a, "GET", "", "")
	require.Equal(t, http.StatusOK, code)
	top := d["top"].([]any)
	require.Len(t, top, 2)
	assert.Equal(t, "b", top[0].(map[string]any)["nickname"])
	assert.Equal(t, float64(5), top[0].(map[string]any)["correct"])
	assert.Equal(t, "a", top[1].(map[string]any)["nickname"])
	assert.Equal(t, float64(2), d["me"].(map[string]any)["rank"])

	// C: 열기만 하고 답 없이 10초 지나면 끝난 것으로 본다.
	for no := 1; no <= 5; no++ {
		_, _, _ = e.open(c, no)
	}
	_, d, _ = e.call(QuizToday, c, "GET", "", "")
	assert.Equal(t, false, d["finished"])
	adv(10 * time.Second)
	_, d, _ = e.call(QuizToday, c, "GET", "", "")
	assert.Equal(t, true, d["finished"])
	assert.Equal(t, float64(0), d["correct"])
}

func TestQuizGuestUnauthorized(t *testing.T) {
	db := pkg.NewTestPG(t)
	e := &quizEnv{t: t, db: db, now: time.Now()}
	for _, h := range []func(*sql.DB, func() time.Time) gin.HandlerFunc{QuizToday, QuizRanking} {
		code, _, _ := e.call(h, 0, "GET", "", "")
		assert.Equal(t, http.StatusUnauthorized, code)
	}
}

func TestQuizTodayNoSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	e := &quizEnv{t: t, db: db, now: time.Now()}
	m := addQuizMember(t, db, "a")
	for _, h := range []func(*sql.DB, func() time.Time) gin.HandlerFunc{QuizToday, QuizOpen} {
		code, _, _ := e.call(h, m, "GET", "1", "")
		assert.Equal(t, http.StatusServiceUnavailable, code)
	}
}

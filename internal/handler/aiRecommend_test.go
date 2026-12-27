package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func callAi(t *testing.T, db *sql.DB, id int64, body string) (int, map[string]any) {
	return callAiWith(t, db, pkg.NewTestRedis(t), id, body)
}

func callAiWith(t *testing.T, db *sql.DB, rdb *redis.Client, id int64, body string) (int, map[string]any) {
	c, rec := pkg.NewTestGinContext("POST", "/functionCallingWithTypes", body)
	c.Set("memberId", id)
	c.Set("gender", "MALE")
	c.Set("birthYear", "1990")
	FunctionCallingWithTypesRecommedation(db, rdb, airec.Deps{DB: db})(c)
	var out struct{ Data map[string]any }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return rec.Code, out.Data
}

func seedSongs(t *testing.T, db *sql.DB, n int) {
	for i := 1; i <= n; i++ {
		_, err := db.Exec(`insert into song_info (song_name, artist_name, genre, tj_score, song_number) values ($1,$2,'발라드',$3,$4)`,
			fmt.Sprintf("곡%d", i), fmt.Sprintf("가수%d", i), float64(i), 5000+i)
		require.NoError(t, err)
	}
}

func TestAiRecommendReturnsReasons(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	seedSongs(t, db, 5)
	code, d := callAi(t, db, id, `{"userInput":"발라드 추천해줘"}`)
	require.Equal(t, http.StatusOK, code)
	songs := d["songs"].([]any)
	require.NotEmpty(t, songs)
	s := songs[0].(map[string]any)
	assert.IsType(t, []any{}, s["reasons"])
	for _, k := range []string{"songId", "songName", "singerName", "isKeep", "keepCount", "commentCount", "melonLink"} {
		assert.Contains(t, s, k)
	}
	assert.Contains(t, d, "message")
}

func TestAiRecommendEmptyInput400(t *testing.T) {
	db := pkg.NewTestPG(t)
	c, rec := pkg.NewTestGinContext("POST", "/x", `{"userInput":"   "}`)
	c.Set("memberId", int64(1))
	c.Set("gender", "MALE")
	c.Set("birthYear", "1990")
	FunctionCallingWithTypesRecommedation(db, nil, airec.Deps{DB: db})(c)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestAiRecommendLogsSearch(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	seedSongs(t, db, 3)
	code, _ := callAi(t, db, id, `{"userInput":"발라드"}`)
	require.Equal(t, http.StatusOK, code)
	var n int
	for i := 0; i < 20; i++ {
		require.NoError(t, db.QueryRow(`select count(*) from llm_search_log where member_id = $1`, id).Scan(&n))
		if n == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	assert.Equal(t, 1, n)
	var path string
	var songs int
	require.NoError(t, db.QueryRow(`select path, coalesce(array_length(song_ids, 1), 0) from llm_search_log where member_id = $1`, id).Scan(&path, &songs))
	assert.Equal(t, "fallback", path) // no Gemini in this test
	assert.Equal(t, 3, songs)
}

// The app rates an answer by this number.
func TestAiRecommendReturnsLogId(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	seedSongs(t, db, 3)
	code, d := callAi(t, db, id, `{"userInput":"발라드"}`)
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, d, "logId")
	var member int64
	var text string
	require.NoError(t, db.QueryRow(`select member_id, search_text from llm_search_log where llm_search_log_id = $1`, d["logId"]).Scan(&member, &text))
	assert.Equal(t, id, member)
	assert.Equal(t, "발라드", text)
}

// A failed log never costs the member the answer; there is just nothing to rate.
func TestAiRecommendAnswersWhenLogFails(t *testing.T) {
	db := pkg.NewTestPG(t)
	_, err := db.Exec(`alter table llm_search_log drop column plan`)
	require.NoError(t, err)
	id := addTestMember(t, db)
	seedSongs(t, db, 3)
	code, d := callAi(t, db, id, `{"userInput":"발라드"}`)
	require.Equal(t, http.StatusOK, code)
	assert.Len(t, d["songs"], 3)
	assert.NotContains(t, d, "logId")
}

func TestAiRecommendNoLimitByDefault(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	id := addTestMember(t, db)
	seedSongs(t, db, 5)
	for i := 0; i < 7; i++ {
		code, d := callAiWith(t, db, rdb, id, `{"userInput":"발라드"}`)
		require.Equal(t, http.StatusOK, code)
		assert.NotEmpty(t, d["songs"])
		assert.NotContains(t, d, "remaining")
		assert.NotContains(t, d, "limited")
	}
	keys, err := rdb.Keys(t.Context(), "airec:quota:*").Result()
	require.NoError(t, err)
	assert.Empty(t, keys)
}

func TestAiRecommendLimited(t *testing.T) {
	t.Setenv("AI_DAILY_FREE", "5")
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	id := addTestMember(t, db)
	seedSongs(t, db, 5)
	for i := 1; i <= 5; i++ {
		code, d := callAiWith(t, db, rdb, id, `{"userInput":"발라드"}`)
		require.Equal(t, http.StatusOK, code)
		assert.NotEmpty(t, d["songs"])
		assert.EqualValues(t, 5-i, d["remaining"])
	}
	code, d := callAiWith(t, db, rdb, id, `{"userInput":"발라드"}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, d["limited"])
	assert.Equal(t, true, d["canWatchAd"])
	assert.Equal(t, []any{}, d["songs"])
	assert.Equal(t, "오늘 AI 추천 5번을 다 썼어요", d["message"])
	assert.NotContains(t, d, "logId") // nothing was answered, nothing to rate
	var n int
	for i := 0; i < 20; i++ {
		require.NoError(t, db.QueryRow(`select count(*) from llm_search_log where member_id = $1`, id).Scan(&n))
		if n == 5 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	assert.Equal(t, 5, n)
}

// Released apps send no lang: a Korean member asking for "BTS" must not switch to the foreign prompt.
func TestAiRecommendAppLang(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	for body, want := range map[string]bool{`{"userInput":"BTS","lang":"th"}`: true, `{"userInput":"BTS","lang":"ko"}`: false, `{"userInput":"BTS"}`: false} {
		var foreign atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if b, _ := io.ReadAll(r.Body); strings.Contains(string(b), "Vietnamese") {
				foreign.Store(true)
			}
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		c, rec := pkg.NewTestGinContext("POST", "/x", body)
		c.Set("memberId", id)
		c.Set("gender", "MALE")
		c.Set("birthYear", "1990")
		FunctionCallingWithTypesRecommedation(db, nil, airec.Deps{DB: db, Gemini: &airec.Gemini{Key: "k", BaseURL: srv.URL, Model: "m", EmbedModel: "e", HTTP: srv.Client()}})(c)
		srv.Close()
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, want, foreign.Load(), body)
	}
}

// AI_PLAN empty keeps the old path; a list of ids switches only those members and does not count their questions.
func TestAiRecommendPlanSwitch(t *testing.T) {
	t.Setenv("AI_DAILY_FREE", "5")
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	seedSongs(t, db, 5)
	on, off := addTestMember(t, db), insMember(t, db, "off@t.com", "KAKAO_KEY", "둘")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"candidates":[{"content":{"parts":[{"text":"{\"understood\":\"발라드\",\"tags\":[\"ballads\"],\"reply\":\"잔잔한 곡이에요\",\"perfect\":[1],\"good\":[],\"wrong\":[2,3,4,5]}"}]}}]}`)
	}))
	defer srv.Close()
	call := func(id int64) map[string]any {
		c, rec := pkg.NewTestGinContext("POST", "/x", `{"userInput":"발라드"}`)
		c.Set("memberId", id)
		c.Set("gender", "MALE")
		c.Set("birthYear", "1990")
		FunctionCallingWithTypesRecommedation(db, rdb, airec.Deps{DB: db, RDB: rdb, Gemini: &airec.Gemini{Key: "k", BaseURL: srv.URL, Model: "m", EmbedModel: "e", HTTP: srv.Client()}})(c)
		require.Equal(t, http.StatusOK, rec.Code)
		var out struct{ Data map[string]any }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return out.Data
	}
	path := func(id int64) (p string, hasPlan bool) {
		require.Eventually(t, func() bool {
			return db.QueryRow(`select path, plan is not null from llm_search_log where member_id = $1 order by llm_search_log_id desc limit 1`, id).Scan(&p, &hasPlan) == nil
		}, 2*time.Second, 20*time.Millisecond)
		return
	}

	t.Setenv("AI_PLAN", fmt.Sprintf(" %d, 999999", on))
	d := call(on)
	assert.Len(t, d["songs"], 1)
	assert.Equal(t, "잔잔한 곡이에요", d["message"])
	assert.NotContains(t, d, "remaining")
	p, has := path(on)
	assert.Equal(t, "plan", p)
	assert.True(t, has)

	d = call(off)
	assert.Contains(t, d, "remaining")
	p, has = path(off)
	assert.Equal(t, "gemini", p)
	assert.False(t, has)

	t.Setenv("AI_PLAN", "all")
	assert.Contains(t, call(off), "remaining") // everyone still has the daily limit
}

func TestAiFlag(t *testing.T) {
	for v, want := range map[string]bool{"": false, "7": true, "1, 7 ,9": true, "77": false, "all": true, "on": false} {
		t.Setenv("AI_PLAN", v)
		got, _ := aiFlag("AI_PLAN", 7)
		assert.Equal(t, want, got, v)
	}
	t.Setenv("AI_PLAN", "7")
	_, listed := aiFlag("AI_PLAN", 7)
	assert.True(t, listed)
	t.Setenv("AI_PLAN", "all")
	_, listed = aiFlag("AI_PLAN", 7)
	assert.False(t, listed)
	// everyone on, the test account still named: it keeps skipping the daily limit
	for _, v := range []string{"all,7", "all, 7", "7,all"} {
		t.Setenv("AI_PLAN", v)
		on, listed := aiFlag("AI_PLAN", 7)
		assert.True(t, on && listed, v)
		on, listed = aiFlag("AI_PLAN", 8)
		assert.True(t, on, v)
		assert.False(t, listed, v)
	}
	t.Setenv("AI_PLAN", "all")
	on, listed := aiFlag("AI_PLAN", 0)
	assert.True(t, on)
	assert.False(t, listed)
}

func TestAiFlagIgnoresMissingMember(t *testing.T) {
	t.Setenv("AI_PLAN", "0")
	on, _ := aiFlag("AI_PLAN", 0)
	assert.False(t, on)
}

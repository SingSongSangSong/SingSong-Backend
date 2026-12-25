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

// The server may roll out before the path/song_ids columns exist; the search is still logged.
func TestAiRecommendLogsSearchWithoutNewColumns(t *testing.T) {
	db := pkg.NewTestPG(t)
	_, err := db.Exec(`alter table llm_search_log drop column path, drop column song_ids`)
	require.NoError(t, err)
	id := addTestMember(t, db)
	seedSongs(t, db, 3)
	code, _ := callAi(t, db, id, `{"userInput":"발라드"}`)
	require.Equal(t, http.StatusOK, code)
	var n int
	for i := 0; i < 20 && n == 0; i++ {
		time.Sleep(50 * time.Millisecond)
		require.NoError(t, db.QueryRow(`select count(*) from llm_search_log where member_id = $1`, id).Scan(&n))
	}
	assert.Equal(t, 1, n)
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

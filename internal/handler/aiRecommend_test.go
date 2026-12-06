package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func callAi(t *testing.T, db *sql.DB, id int64, body string) (int, map[string]any) {
	c, rec := pkg.NewTestGinContext("POST", "/functionCallingWithTypes", body)
	c.Set("memberId", id)
	c.Set("gender", "MALE")
	c.Set("birthYear", "1990")
	FunctionCallingWithTypesRecommedation(db, pkg.NewTestRedis(t), airec.Deps{DB: db})(c)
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
}

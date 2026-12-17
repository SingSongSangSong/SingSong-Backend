package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedWorldcupSongs(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		_, err := db.Exec(`insert into song_info (song_name, artist_name, album, melon_likes, song_number, ballads)
			values ($1,$2,$3,$4,$5,true)`, fmt.Sprintf("곡%d", i), fmt.Sprintf("가수%d", i), fmt.Sprintf("http://img/%d", i), 1000-i, 1000+i)
		require.NoError(t, err)
	}
}

func wcCall(t *testing.T, h gin.HandlerFunc, member int64, method, body string, params gin.Params) (int, map[string]any) {
	t.Helper()
	c, rec := pkg.NewTestGinContext(method, "/worldcup", body)
	c.Set("memberId", member)
	c.Params = params
	h(c)
	var out struct{ Data map[string]any }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Data
}

func TestWorldcupFinishHandler(t *testing.T) {
	db := pkg.NewTestPG(t)
	a, b := addQuizMember(t, db, "a"), addQuizMember(t, db, "b")
	now := func() time.Time { return time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC) }
	start, finish := WorldcupStart(db), WorldcupFinish(db, now)

	// 주제 목록, 모르는 주제 404, 곡 부족 503.
	code, _ := wcCall(t, WorldcupThemes(db), a, "GET", "", nil)
	assert.Equal(t, http.StatusOK, code)
	code, _ = wcCall(t, start, a, "POST", "", gin.Params{{Key: "theme", Value: "nope"}})
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = wcCall(t, start, a, "POST", "", gin.Params{{Key: "theme", Value: "ballads"}})
	assert.Equal(t, http.StatusServiceUnavailable, code)
	code, _ = wcCall(t, start, 0, "POST", "", gin.Params{{Key: "theme", Value: "ballads"}})
	assert.Equal(t, http.StatusUnauthorized, code)

	seedWorldcupSongs(t, db, 30)
	good := `{"winners":[0,2,4,6,8,10,12,14,0,4,8,12,0,8,8]}`
	startPlay := func(m int64) (string, []any) {
		code, d := wcCall(t, start, m, "POST", "", gin.Params{{Key: "theme", Value: "ballads"}})
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, "발라드 월드컵", d["name"])
		es := d["entries"].([]any)
		require.Len(t, es, 16)
		return fmt.Sprintf("%.0f", d["playId"].(float64)), es
	}
	fin := func(m int64, id, body string) (int, map[string]any) {
		return wcCall(t, finish, m, "POST", body, gin.Params{{Key: "id", Value: id}})
	}
	id, es := startPlay(a)

	code, _ = fin(a, "abc", good)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = fin(a, "999999", good)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = fin(b, id, good)
	assert.Equal(t, http.StatusForbidden, code)
	// 대진 틀림·개수 틀림 → 400, 통계 안 바뀜, 판은 안 끝난 채.
	code, _ = fin(a, id, strings.Replace(good, "[0,2", "[2,2", 1))
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = fin(a, id, `{"winners":[0,2,4]}`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = fin(a, id, `{}`)
	assert.Equal(t, http.StatusBadRequest, code)
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from worldcup_play where finished_at is not null`).Scan(&n))
	assert.Equal(t, 0, n)

	code, d := fin(a, id, good)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, es[8].(map[string]any)["key"], d["winner"].(map[string]any)["key"])
	assert.Equal(t, true, d["firstWin"])
	assert.Equal(t, float64(1), d["winRate"])
	top := d["top"].([]any)
	require.Len(t, top, 1)
	assert.Equal(t, float64(1), top[0].(map[string]any)["wins"])

	code, _ = fin(a, id, good)
	assert.Equal(t, http.StatusConflict, code)
}

func TestWorldcupFirstWinMeansFirstEver(t *testing.T) {
	db := pkg.NewTestPG(t)
	a := addQuizMember(t, db, "a")
	now := func() time.Time { return time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC) }
	start, finish := WorldcupStart(db), WorldcupFinish(db, now)
	seedWorldcupSongs(t, db, 30)
	play := func() string {
		code, d := wcCall(t, start, a, "POST", "", gin.Params{{Key: "theme", Value: "ballads"}})
		require.Equal(t, http.StatusOK, code)
		return fmt.Sprintf("%.0f", d["playId"].(float64))
	}
	fin := func(id, body string) map[string]any {
		code, d := wcCall(t, finish, a, "POST", body, gin.Params{{Key: "id", Value: id}})
		require.Equal(t, http.StatusOK, code)
		return d
	}
	first := play()
	assert.Equal(t, true, fin(first, `{"winners":[0,2,4,6,8,10,12,14,0,4,8,12,0,8,8]}`)["firstWin"])
	// 같은 대진(같은 곡들)에서 같은 곡이 또 우승 → 첫 우승 아님.
	second := play()
	_, err := db.Exec(`update worldcup_play set entries=(select entries from worldcup_play where worldcup_play_id=$1) where worldcup_play_id=$2`, first, second)
	require.NoError(t, err)
	assert.Equal(t, false, fin(second, `{"winners":[0,2,4,6,8,10,12,14,0,4,8,12,0,8,8]}`)["firstWin"])
	// 다른 곡의 첫 우승 → true.
	third := play()
	_, err = db.Exec(`update worldcup_play set entries=(select entries from worldcup_play where worldcup_play_id=$1) where worldcup_play_id=$2`, first, third)
	require.NoError(t, err)
	assert.Equal(t, true, fin(third, `{"winners":[1,3,5,7,9,11,13,15,1,5,9,13,1,9,9]}`)["firstWin"])
}

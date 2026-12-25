package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listSung(t *testing.T, db *sql.DB, m int64) []map[string]any {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/songs/sung", "")
	memberCtx(m)(c)
	ListSung(db)(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out struct{ Data []map[string]any }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.NotNil(t, out.Data) // [] not null
	return out.Data
}

func putKey(t *testing.T, db *sql.DB, m, song int64, body string) int {
	t.Helper()
	c, rec := pkg.NewTestGinContext("PUT", "/songs/my-key", body)
	memberCtx(m)(c)
	c.Params = gin.Params{{Key: "songId", Value: fmt.Sprint(song)}}
	PutMyKey(db)(c)
	return rec.Code
}

func addSung(t *testing.T, db *sql.DB, m, song int64, at string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into member_action (member_id, song_info_id, action_type, action_score, created_at)
		values ($1,$2,'SING',3,$3) returning member_action_id`, m, song, at).Scan(&id))
	return id
}

// 하루는 새벽 6시(한국)에 바뀌고, 같은 곡도 부른 날마다 한 줄씩 나온다.
func TestListSungByNight(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	s := addSongs(t, db, 2)
	assert.Empty(t, listSung(t, db, m))

	addSung(t, db, m, s[0], "2026-12-20T20:00:00+09:00")
	addSung(t, db, m, s[1], "2026-12-21T01:00:00+09:00")
	last := addSung(t, db, m, s[0], "2026-12-21T06:00:00+09:00")
	require.Equal(t, http.StatusOK, putKey(t, db, m, s[0], `{"key":0}`))
	addAction(t, db, m, s[1], "KEEP")
	addSung(t, db, m+100, s[1], "2026-12-22T20:00:00+09:00")

	got := listSung(t, db, m)
	require.Len(t, got, 3)
	assert.Equal(t, []any{"2026-12-21", "2026-12-20", "2026-12-20"}, []any{got[0]["sungOn"], got[1]["sungOn"], got[2]["sungOn"]})
	assert.Equal(t, []any{float64(s[0]), float64(s[1]), float64(s[0])}, []any{got[0]["songId"], got[1]["songId"], got[2]["songId"]})
	assert.Equal(t, float64(last), got[0]["sungId"])
	assert.Equal(t, 0.0, got[0]["myKey"]) // 원키는 0, 안 적은 곡은 null
	assert.Contains(t, got[1], "myKey")
	assert.Nil(t, got[1]["myKey"])
}

func TestAddSung(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	s := addSongs(t, db, 3)
	_, err := db.Exec(`update song_info set deleted_at = now() where song_info_id = $1`, s[2])
	require.NoError(t, err)
	callSong(t, SingSong(db), m, "POST", s[0]) // 방금 적은 곡

	code, data := callKeep(t, AddSung(db), m, "POST", "/", fmt.Sprintf(`{"songIds":[%d,%d,%d,%d,999999]}`, s[0], s[1], s[1], s[2]))
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, 1.0, data["added"])
	live, all, score := singRows(t, db, m, s[1])
	assert.Equal(t, []any{1, 1, 3.0}, []any{live, all, score})
	assert.Equal(t, 1, countRows(t, db, "member_action where song_info_id = $1 and gender = 'MALE' and birthyear = 1990", s[1]))
	live, _, _ = singRows(t, db, m, s[0])
	assert.Equal(t, 1, live)

	for _, body := range []string{`{}`, `{"songIds":[]}`, `x`, `{"songIds":[1` + strings.Repeat(",1", 50) + `]}`} {
		code, _ = callKeep(t, AddSung(db), m, "POST", "/", body)
		assert.Equal(t, http.StatusBadRequest, code, body)
	}
}

func TestDeleteSungOnlyMine(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	s := addSongs(t, db, 1)[0]
	old := addSung(t, db, m, s, "2026-01-01T20:00:00+09:00")
	keep := addSung(t, db, m, s, "2026-01-02T20:00:00+09:00")
	others := addSung(t, db, m+100, s, "2026-01-01T20:00:00+09:00")
	del := func(id int64) int {
		c, rec := pkg.NewTestGinContext("DELETE", "/songs/sung", "")
		memberCtx(m)(c)
		c.Params = gin.Params{{Key: "sungId", Value: fmt.Sprint(id)}}
		DeleteSung(db)(c)
		return rec.Code
	}
	assert.Equal(t, http.StatusOK, del(old))
	assert.Equal(t, http.StatusOK, del(old))
	assert.Equal(t, http.StatusOK, del(others))
	got := listSung(t, db, m)
	require.Len(t, got, 1)
	assert.Equal(t, float64(keep), got[0]["sungId"])
	assert.Equal(t, 1, countRows(t, db, "member_action where member_action_id = $1 and deleted_at is null", others))
}

func TestMyKey(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	s := addSongs(t, db, 1)[0]
	info := func(id int64) any {
		code, data := callSong(t, GetSongInfo(db), id, "GET", s)
		require.Equal(t, http.StatusOK, code)
		require.Contains(t, data, "myKey")
		return data["myKey"]
	}
	assert.Nil(t, info(m))
	for _, k := range []int{-2, 0, 6, -6} {
		require.Equal(t, http.StatusOK, putKey(t, db, m, s, fmt.Sprintf(`{"key":%d}`, k)))
		assert.Equal(t, float64(k), info(m))
	}
	assert.Nil(t, info(m+100)) // 남에게는 안 보인다
	for _, body := range []string{`{"key":7}`, `{"key":-7}`, `{"key":"a"}`, `x`} {
		assert.Equal(t, http.StatusBadRequest, putKey(t, db, m, s, body), body)
	}
	assert.Equal(t, -6.0, info(m))
	assert.Equal(t, http.StatusNotFound, putKey(t, db, m, 999999, `{"key":1}`))
	require.Equal(t, http.StatusOK, putKey(t, db, m, s, `{"key":null}`))
	assert.Nil(t, info(m))
}

func TestSungNeedsMember(t *testing.T) {
	db := pkg.NewTestPG(t)
	s := addSongs(t, db, 1)[0]
	for name, h := range map[string]gin.HandlerFunc{"list": ListSung(db), "add": AddSung(db), "delete": DeleteSung(db), "key": PutMyKey(db)} {
		c, rec := pkg.NewTestGinContext("POST", "/", fmt.Sprintf(`{"songIds":[%d],"key":1}`, s))
		memberCtx(0)(c)
		c.Params = gin.Params{{Key: "songId", Value: fmt.Sprint(s)}, {Key: "sungId", Value: "1"}}
		h(c)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, name)
	}
}

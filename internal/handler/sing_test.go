package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func callSong(t *testing.T, h gin.HandlerFunc, memberID int64, method string, songID int64) (int, map[string]any) {
	t.Helper()
	c, rec := pkg.NewTestGinContext(method, "/songs", "")
	c.Set("memberId", memberID)
	c.Params = gin.Params{{Key: "songId", Value: fmt.Sprint(songID)}}
	h(c)
	var out struct{ Data map[string]any }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Data
}

func singRows(t *testing.T, db *sql.DB, m, song int64) (live, all int, score float64) {
	t.Helper()
	require.NoError(t, db.QueryRow(`select count(*) filter (where deleted_at is null), count(*), coalesce(max(action_score),0)
		from member_action where member_id=$1 and song_info_id=$2 and action_type='SING'`, m, song).Scan(&live, &all, &score))
	return
}

func TestSingTwiceWithin6hIsOne(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, s := addTestMember(t, db), addTestSong(t, db, 1)
	for i := 0; i < 2; i++ {
		code, data := callSong(t, SingSong(db), m, "POST", s)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, true, data["isSungToday"])
	}
	live, all, score := singRows(t, db, m, s)
	assert.Equal(t, 1, live)
	assert.Equal(t, 1, all)
	assert.Equal(t, 3.0, score)
}

func TestSingAfter6hAddsNew(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, s := addTestMember(t, db), addTestSong(t, db, 1)
	_, err := db.Exec(`insert into member_action (member_id, song_info_id, action_type, action_score, created_at) values ($1,$2,'SING',3, now() - interval '7 hours')`, m, s)
	require.NoError(t, err)
	got, err := sungToday(t.Context(), db, m)
	require.NoError(t, err)
	assert.Empty(t, got)

	code, _ := callSong(t, SingSong(db), m, "POST", s)
	require.Equal(t, http.StatusOK, code)
	_, all, _ := singRows(t, db, m, s)
	assert.Equal(t, 2, all)
	got, err = sungToday(t.Context(), db, m)
	require.NoError(t, err)
	assert.Equal(t, []int64{s}, got)
}

func TestUnsing(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, s := addTestMember(t, db), addTestSong(t, db, 1)
	callSong(t, SingSong(db), m, "POST", s)
	code, data := callSong(t, UnsingSong(db), m, "DELETE", s)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, false, data["isSungToday"])
	got, err := sungToday(t.Context(), db, m)
	require.NoError(t, err)
	assert.Empty(t, got)
	live, all, _ := singRows(t, db, m, s)
	assert.Equal(t, 0, live)
	assert.Equal(t, 1, all)

	callSong(t, SingSong(db), m, "POST", s)
	got, _ = sungToday(t.Context(), db, m)
	assert.Equal(t, []int64{s}, got)
}

func TestSingUnknownSong404(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	code, _ := callSong(t, SingSong(db), m, "POST", 999999)
	assert.Equal(t, http.StatusNotFound, code)
}

func TestSongInfoIsSungToday(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, s := addTestMember(t, db), addTestSong(t, db, 1)
	_, data := callSong(t, GetSongInfo(db), m, "GET", s)
	assert.Equal(t, false, data["isSungToday"])
	callSong(t, SingSong(db), m, "POST", s)
	_, data = callSong(t, GetSongInfo(db), m, "GET", s)
	assert.Equal(t, true, data["isSungToday"])
}

func TestSingDeletedSong404(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, s := addTestMember(t, db), addTestSong(t, db, 1)
	_, err := db.Exec(`update song_info set deleted_at = now() where song_info_id = $1`, s)
	require.NoError(t, err)
	code, _ := callSong(t, SingSong(db), m, "POST", s)
	assert.Equal(t, http.StatusNotFound, code)
}

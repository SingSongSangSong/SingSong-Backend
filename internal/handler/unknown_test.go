package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unknownRows(t *testing.T, db *sql.DB, m, song int64) (live, all int, score float64) {
	t.Helper()
	require.NoError(t, db.QueryRow(`select count(*) filter (where deleted_at is null), count(*), coalesce(max(action_score),0)
		from member_action where member_id=$1 and song_info_id=$2 and action_type='UNKNOWN'`, m, song).Scan(&live, &all, &score))
	return
}

func listUnknown(t *testing.T, db *sql.DB, m int64) (int, []any) {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/songs/unknown", "")
	memberCtx(m)(c)
	ListUnknown(db)(c)
	var out struct{ Data []any }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Data
}

func TestUnknownMarkListUnmark(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	s := addSongs(t, db, 2)[0]
	for i := 0; i < 2; i++ {
		code, data := callSong(t, MarkUnknown(db), m, "POST", s)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, true, data["isUnknown"])
	}
	live, all, score := unknownRows(t, db, m, s)
	assert.Equal(t, 1, live)
	assert.Equal(t, 1, all)
	assert.Equal(t, 0.0, score)

	code, list := listUnknown(t, db, m)
	require.Equal(t, http.StatusOK, code)
	require.Len(t, list, 1)
	assert.Equal(t, float64(s), list[0].(map[string]any)["songId"])

	code, data := callSong(t, UnmarkUnknown(db), m, "DELETE", s)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, false, data["isUnknown"])
	code, list = listUnknown(t, db, m)
	require.Equal(t, http.StatusOK, code)
	assert.NotNil(t, list) // [] not null
	assert.Empty(t, list)

	code, _ = callSong(t, UnmarkUnknown(db), m, "DELETE", s)
	assert.Equal(t, http.StatusOK, code)

	got, err := unknownSongIDs(t.Context(), db, 0)
	require.NoError(t, err)
	assert.NotNil(t, got)
	assert.Empty(t, got)
}

func TestUnknownGuest401(t *testing.T) {
	db := pkg.NewTestPG(t)
	s := addTestSong(t, db, 1)
	code, _ := callSong(t, MarkUnknown(db), 0, "POST", s)
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = callSong(t, UnmarkUnknown(db), 0, "DELETE", s)
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = listUnknown(t, db, 0)
	assert.Equal(t, http.StatusUnauthorized, code)
}

func TestUnknownNoSong404(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	code, _ := callSong(t, MarkUnknown(db), m, "POST", 999999)
	assert.Equal(t, http.StatusNotFound, code)
}

func TestUnknownIDsNewestFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 2)
	callSong(t, MarkUnknown(db), m, "POST", ids[0])
	callSong(t, MarkUnknown(db), m, "POST", ids[1])
	got, err := unknownSongIDs(t.Context(), db, m)
	require.NoError(t, err)
	assert.Equal(t, []int64{ids[1], ids[0]}, got)
}

func TestSongInfoIsUnknown(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, s := addTestMember(t, db), addTestSong(t, db, 1)
	_, data := callSong(t, GetSongInfo(db), m, "GET", s)
	assert.Equal(t, false, data["isUnknown"])
	callSong(t, MarkUnknown(db), m, "POST", s)
	_, data = callSong(t, GetSongInfo(db), m, "GET", s)
	assert.Equal(t, true, data["isUnknown"])
}

package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addKeepList(t *testing.T, db *sql.DB, memberID int64, name string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into keep_list (member_id, keep_name) values ($1,$2) returning keep_list_id`, memberID, name).Scan(&id))
	return id
}

func addKeepSongRow(t *testing.T, db *sql.DB, listID, songID int64) {
	t.Helper()
	_, err := db.Exec(`insert into keep_song (keep_list_id, song_info_id, song_number) values ($1,$2,1)`, listID, songID)
	require.NoError(t, err)
}

func addTestSong(t *testing.T, db *sql.DB, n int) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, song_number) values ($1,'가수',$2) returning song_info_id`, fmt.Sprintf("곡%d", n), 7000+n).Scan(&id))
	return id
}

func callKeep(t *testing.T, h gin.HandlerFunc, memberID int64, method, path, body string) (int, map[string]any) {
	t.Helper()
	c, rec := pkg.NewTestGinContext(method, path, body)
	c.Set("memberId", memberID)
	h(c)
	var out struct{ Data any }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	m, _ := out.Data.(map[string]any)
	if m == nil {
		m = map[string]any{"_": out.Data}
	}
	return rec.Code, m
}

func keepSongIDs(t *testing.T, db *sql.DB, listID int64) []int64 {
	t.Helper()
	rows, err := db.Query(`select song_info_id from keep_song where keep_list_id=$1 and deleted_at is null order by 1`, listID)
	require.NoError(t, err)
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	return ids
}

func TestOldKeepUsesSmallestLiveList(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	a := addKeepList(t, db, m, "A")
	b := addKeepList(t, db, m, "B")
	s1, s2 := addTestSong(t, db, 1), addTestSong(t, db, 2)

	code, _ := callKeep(t, AddSongsToKeep(db), m, "POST", "/v1/keep", fmt.Sprintf(`{"songId":[%d]}`, s1))
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []int64{s1}, keepSongIDs(t, db, a))
	assert.Empty(t, keepSongIDs(t, db, b))

	_, err := db.Exec(`update keep_list set deleted_at=now() where keep_list_id=$1`, a)
	require.NoError(t, err)
	code, _ = callKeep(t, AddSongsToKeep(db), m, "POST", "/v1/keep", fmt.Sprintf(`{"songId":[%d]}`, s2))
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []int64{s2}, keepSongIDs(t, db, b))

	_, d := callKeep(t, GetSongsFromPlaylistV2(db), m, "GET", "/v2/keep?filter=recent", "")
	songs := d["songs"].([]any)
	require.Len(t, songs, 1)
	assert.Equal(t, float64(s2), songs[0].(map[string]any)["songId"])
}

func TestOldKeepCreatesListWhenNone(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	_, err := db.Exec(`update member set nickname='닉' where member_id=$1`, m)
	require.NoError(t, err)
	s1 := addTestSong(t, db, 1)

	code, _ := callKeep(t, AddSongsToKeep(db), m, "POST", "/v1/keep", fmt.Sprintf(`{"songId":[%d]}`, s1))
	require.Equal(t, http.StatusOK, code)

	var n int
	var name string
	require.NoError(t, db.QueryRow(`select count(*), min(keep_name) from keep_list where member_id=$1`, m).Scan(&n, &name))
	assert.Equal(t, 1, n)
	assert.Equal(t, "닉의 플레이리스트", name)

	c, rec := pkg.NewTestGinContext("GET", "/v1/keep", "")
	c.Set("memberId", m)
	GetSongsFromKeep(db)(c)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), fmt.Sprintf(`"songId":%d`, s1))
}

func TestOldKeepDeleteOnlyDefault(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	a := addKeepList(t, db, m, "A")
	b := addKeepList(t, db, m, "B")
	s1 := addTestSong(t, db, 1)
	addKeepSongRow(t, db, a, s1)
	addKeepSongRow(t, db, b, s1)

	code, _ := callKeep(t, DeleteSongsFromKeep(db), m, "DELETE", "/v1/keep", fmt.Sprintf(`{"songIds":[%d]}`, s1))
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, keepSongIDs(t, db, a))
	assert.Equal(t, []int64{s1}, keepSongIDs(t, db, b))
}

func TestKeptSongSetIgnoresDeleted(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	live := addKeepList(t, db, m, "live")
	dead := addKeepList(t, db, m, "dead")
	s1, s2, s3 := addTestSong(t, db, 1), addTestSong(t, db, 2), addTestSong(t, db, 3)
	addKeepSongRow(t, db, live, s1)
	addKeepSongRow(t, db, live, s2)
	addKeepSongRow(t, db, dead, s3)
	_, err := db.Exec(`update keep_song set deleted_at=now() where keep_list_id=$1 and song_info_id=$2`, live, s2)
	require.NoError(t, err)
	_, err = db.Exec(`update keep_list set deleted_at=now() where keep_list_id=$1`, dead)
	require.NoError(t, err)

	set, err := keptSongSet(context.Background(), db, m)
	require.NoError(t, err)
	assert.Equal(t, map[int64]bool{s1: true}, set)
}

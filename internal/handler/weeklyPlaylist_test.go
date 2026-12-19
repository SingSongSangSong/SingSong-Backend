package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addWeeklyPlaylist(t *testing.T, db *sql.DB, title, publishOn string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into weekly_playlist (title, publish_on) values ($1,$2) returning weekly_playlist_id`,
		title, publishOn).Scan(&id))
	return id
}

func TestWeeklyPlaylistHandlers(t *testing.T) {
	db := pkg.NewTestPG(t)
	addWeeklyPlaylist(t, db, "지난주", "2026-12-14")
	this := addWeeklyPlaylist(t, db, "이번주", "2026-12-21")

	at := func(ts time.Time) func() time.Time { return func() time.Time { return ts } }
	sunLate := at(time.Date(2026, 12, 20, 14, 59, 0, 0, time.UTC)) // KST 12-20 23:59
	monStart := at(time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)) // KST 12-21 00:00

	first := func(now func() time.Time) string {
		c, rec := pkg.NewTestGinContext("GET", "/playlists/weekly", "")
		WeeklyPlaylists(db, now)(c)
		require.Equal(t, http.StatusOK, rec.Code)
		var out struct{ Data []map[string]any }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		data := out.Data
		require.NotEmpty(t, data)
		return data[0]["title"].(string)
	}
	assert.Equal(t, "지난주", first(sunLate))
	assert.Equal(t, "이번주", first(monStart))

	one := func(now func() time.Time, id string) int {
		code, _ := wcCall(t, WeeklyPlaylist(db, now), 0, "GET", "", gin.Params{{Key: "id", Value: id}})
		return code
	}
	idStr := func(i int64) string { return strconv.FormatInt(i, 10) }
	assert.Equal(t, http.StatusNotFound, one(sunLate, idStr(this)))
	assert.Equal(t, http.StatusOK, one(monStart, idStr(this)))
	assert.Equal(t, http.StatusNotFound, one(monStart, "abc"))
	assert.Equal(t, http.StatusNotFound, one(monStart, "999999"))
}

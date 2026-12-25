package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelatedSong(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 15)
	_, err := db.Exec(`update song_info set genre = '발라드'`)
	require.NoError(t, err)
	addAction(t, db, m, ids[1], "UNKNOWN")
	deps := airec.Deps{DB: db, RDB: pkg.NewTestRedis(t)}
	call := func(song, query string) (int, map[string]any) {
		c, rec := pkg.NewTestGinContext("GET", "/related?"+query, "")
		memberCtx(m)(c)
		c.Params = gin.Params{{Key: "songId", Value: song}}
		RelatedSong(db, deps)(c)
		var out struct{ Data map[string]any }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return rec.Code, out.Data
	}

	seen := map[int64]bool{}
	for page := 1; page <= 2; page++ { // 13 songs: not the song itself, not the 몰라요 one
		code, data := call(itoa(ids[0]), fmt.Sprintf("page=%d&size=10", page))
		require.Equal(t, http.StatusOK, code)
		got := songIDs(data["songs"])
		assert.Len(t, got, map[int]int{1: 10, 2: 3}[page])
		assert.EqualValues(t, page+1, data["nextPage"])
		for id := range got {
			assert.False(t, seen[id], "song %d on two pages", id)
			seen[id] = true
		}
	}
	assert.NotContains(t, seen, ids[0])
	assert.NotContains(t, seen, ids[1])

	code, data := call(itoa(ids[0]), "page=3&size=10")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []any{}, data["songs"])
	assert.EqualValues(t, 1, data["nextPage"])

	code, _ = call(itoa(ids[0]), "page=9223372036854775807&size=100")
	assert.Equal(t, http.StatusOK, code)
	code, _ = call("abc", "")
	assert.Equal(t, http.StatusBadRequest, code)
}

// Released apps repeat a failed page at once, for as long as the song screen is open.
func TestRelatedSongSlowsDownFailures(t *testing.T) {
	db := pkg.NewTestPG(t)
	require.NoError(t, db.Close())
	c, rec := pkg.NewTestGinContext("GET", "/related?page=2&size=10", "")
	memberCtx(1)(c)
	c.Params = gin.Params{{Key: "songId", Value: "1"}}
	start := time.Now()
	RelatedSong(db, airec.Deps{DB: db})(c)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.GreaterOrEqual(t, time.Since(start), relatedFailDelay)
}

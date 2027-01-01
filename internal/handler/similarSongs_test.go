package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSimilarSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 45)
	// 0~21 ballads, 22~44 dance; song 0 is by 빅뱅, and so is song 1 under a featuring name
	_, err := db.Exec(`update song_info set genre = case when song_info_id <= $1 then '발라드' else '댄스' end`, ids[21])
	require.NoError(t, err)
	for i, name := range map[int]string{0: "빅뱅", 1: "빅뱅(Feat.지은)"} {
		_, err = db.Exec(`update song_info set artist_name = $1, melon_likes = 1e6 where song_info_id = $2`, name, ids[i])
		require.NoError(t, err)
	}
	addAction(t, db, m, ids[2], "UNKNOWN")
	deps := airec.Deps{DB: db, RDB: pkg.NewTestRedis(t)}
	call := func(query string) (int, []int64) {
		c, rec := pkg.NewTestGinContext("GET", "/similar?"+query, "")
		memberCtx(m)(c)
		SimilarSongs(db, deps)(c)
		var out struct{ Data map[string]any }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		if rec.Code != http.StatusOK {
			return rec.Code, nil
		}
		return rec.Code, orderedIDs(out.Data["songs"])
	}

	code, one := call("songIds=" + itoa(ids[0]))
	require.Equal(t, http.StatusOK, code)
	assert.Len(t, one, 20)
	assert.NotContains(t, one, ids[0])
	assert.NotContains(t, one, ids[2], "몰라요 song")
	assert.Contains(t, one, ids[1])

	_, others := call("otherArtists=true&songIds=" + itoa(ids[0]))
	assert.NotContains(t, others, ids[1], "a featuring name is the same artist")
	assert.NotEmpty(t, others)

	_, two := call(fmt.Sprintf("songIds=%d,%d", ids[3], ids[30]))
	require.Len(t, two, 20)
	seen, dance := map[int64]bool{}, 0
	for _, id := range two[:10] {
		if id > ids[21] {
			dance++
		}
	}
	for _, id := range two {
		assert.False(t, seen[id], "song %d twice", id)
		seen[id] = true
	}
	assert.Equal(t, 5, dance, "the picked songs take turns")
	assert.False(t, seen[ids[3]] || seen[ids[30]])

	code, none := call("songIds=999999999")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, []int64{}, append([]int64{}, none...))

	for _, q := range []string{"", "songIds=", "songIds=abc", "songIds=1,2,3,4", "songIds=1,,2"} {
		code, _ = call(q)
		assert.Equal(t, http.StatusBadRequest, code, q)
	}
}

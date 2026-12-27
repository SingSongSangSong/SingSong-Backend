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

func addStarter(t *testing.T, db *sql.DB, kind string, position int, id int64) {
	t.Helper()
	_, err := db.Exec(`insert into starter_song (kind, position, song_info_id) values ($1,$2,$3)`, kind, position, id)
	require.NoError(t, err)
}

// 고른 종류를 번갈아 주고, 한 종류가 먼저 떨어지면 남은 종류가 이어진다.
func TestStarterSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i, s := range []struct{ kind, name string }{{"cpop", "c1"}, {"cpop", "c2"}, {"cpop", "c3"}, {"kpop", "k1"}, {"kpop", "k2"}, {"pop", "p1"}, {"pop", "p2"}, {"pop", "p3"}} {
		addStarter(t, db, s.kind, i+1, addNamedSong(t, db, s.name, "가수 "+s.name, 100+i, 1))
	}
	_, err := db.Exec(`update song_info set is_mr = (song_name = 'p1'), is_live = (song_name = 'p2'), deleted_at = case when song_name = 'p3' then now() end where song_name like 'p%'`)
	require.NoError(t, err)

	get := func(query string) (int, []StarterSong, string) {
		c, rec := pkg.NewTestGinContext(http.MethodGet, "/api/v1/songs/starter"+query, "")
		StarterSongs(db)(c)
		var res struct{ Data []StarterSong }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res), rec.Body.String())
		return rec.Code, res.Data, rec.Body.String()
	}
	names := func(query string) []string {
		code, songs, body := get(query)
		assert.Equal(t, 200, code, body)
		out := []string{}
		for i, s := range songs {
			assert.Equal(t, i+1, s.Ranking)
			assert.Equal(t, map[byte]string{'c': "cpop", 'k': "kpop"}[s.SongName[0]], s.Kind)
			out = append(out, s.SongName)
		}
		return out
	}
	assert.Equal(t, []string{"c1", "k1", "c2", "k2", "c3"}, names("?kinds=cpop,kpop"))
	assert.Equal(t, []string{"k1", "k2"}, names("?kinds=kpop,kpop"))
	_, songs, _ := get("?kinds=cpop")
	require.Len(t, songs, 3)
	assert.Equal(t, 100, songs[0].SongNumber)
	assert.Equal(t, "가수 c1", songs[0].ArtistName)
	assert.NotZero(t, songs[0].SongInfoId)

	_, err = db.Exec(`update song_info set deleted_at = now() where song_name = 'c1'`)
	require.NoError(t, err)
	assert.Equal(t, []string{"c2", "k1", "c3", "k2"}, names("?kinds=cpop,kpop"))

	for _, empty := range []string{"?kinds=pop", "?kinds=jpop"} {
		code, _, body := get(empty)
		assert.Equal(t, 200, code)
		assert.Contains(t, body, `"data":[]`, empty)
	}
	for _, bad := range []string{"", "?kinds=", "?kinds=trot", "?kinds=kpop,trot"} {
		code, _, _ := get(bad)
		assert.Equal(t, 400, code, bad)
	}
}

package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func callSingNow(t *testing.T, db *sql.DB, set func(c interface{ Set(string, any) })) (int, map[string]any) {
	c, rec := pkg.NewTestGinContext("GET", "/sing-now", "")
	set(c)
	SingNow(db, airec.Deps{DB: db})(c)
	var out struct{ Data map[string]any }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return rec.Code, out.Data
}

func memberCtx(id int64) func(c interface{ Set(string, any) }) {
	return func(c interface{ Set(string, any) }) {
		c.Set("memberId", id)
		c.Set("gender", "MALE")
		c.Set("birthYear", "1990")
	}
}

func TestSingNowNeedsTaste(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	code, d := callSingNow(t, db, memberCtx(id))
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, d["needsTaste"])
	assert.Equal(t, []any{}, d["songs"])
}

func TestSingNowReturnsSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	for i := 1; i <= 25; i++ {
		_, err := db.Exec(`insert into song_info (song_name, artist_name, genre, artist_gender, tj_score, song_number, ballads) values ($1,$2,'발라드','남성',$3,$4,true)`,
			fmt.Sprintf("곡%d", i), fmt.Sprintf("가수%d", i), float64(i), 5000+i)
		require.NoError(t, err)
	}
	_, err := db.Exec(`insert into member_preference (member_id, tags) values ($1, '{ballads}')`, id)
	require.NoError(t, err)
	code, d := callSingNow(t, db, memberCtx(id))
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, false, d["needsTaste"])
	songs := d["songs"].([]any)
	require.Len(t, songs, 20)
	s := songs[0].(map[string]any)
	assert.Greater(t, s["songNumber"].(float64), float64(0))
	assert.NotEmpty(t, s["reasons"])
}

func TestSingNowGuest(t *testing.T) {
	db := pkg.NewTestPG(t)
	code, d := callSingNow(t, db, func(c interface{ Set(string, any) }) {
		c.Set("memberId", int64(0))
		c.Set("gender", "Unknown")
		c.Set("birthYear", 0)
	})
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, d["needsTaste"])
}

func TestSingNowBasis(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	for i := 1; i <= 5; i++ {
		_, err := db.Exec(`insert into song_info (song_name, artist_name, artist_gender, tj_score, song_number, ballads, breakup) values ($1,$2,'남성',$3,$4,true,true)`,
			fmt.Sprintf("곡%d", i), fmt.Sprintf("가수%d", i), float64(i), 5000+i)
		require.NoError(t, err)
	}
	_, err := db.Exec(`insert into member_preference (member_id, tags) values ($1, '{ballads,breakup}')`, id)
	require.NoError(t, err)
	_, d := callSingNow(t, db, memberCtx(id))
	assert.Equal(t, "발라드·이별 · 남자 노래", d["basis"])

	var kl int64
	require.NoError(t, db.QueryRow(`insert into keep_list (member_id, keep_name) values ($1, 'k') returning keep_list_id`, id).Scan(&kl))
	_, err = db.Exec(`insert into keep_song (keep_list_id, song_info_id, song_number) select $1, song_info_id, song_number from song_info limit 1`, kl)
	require.NoError(t, err)
	_, d = callSingNow(t, db, memberCtx(id))
	assert.Equal(t, "발라드·이별 · 남자 노래 · 보관한 곡 포함", d["basis"])

	_, err = db.Exec(`update member_preference set sing_gender = 'any' where member_id = $1`, id)
	require.NoError(t, err)
	_, d = callSingNow(t, db, memberCtx(id))
	assert.Equal(t, "발라드·이별 · 보관한 곡 포함", d["basis"])
}

func TestSingNowSkipsUnknown(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	var songs []int64
	for i := 1; i <= 25; i++ {
		var s int64
		require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, genre, artist_gender, tj_score, song_number, ballads) values ($1,$2,'발라드','남성',$3,$4,true) returning song_info_id`,
			fmt.Sprintf("곡%d", i), fmt.Sprintf("가수%d", i), float64(i), 5000+i).Scan(&s))
		songs = append(songs, s)
	}
	_, err := db.Exec(`insert into member_preference (member_id, tags) values ($1, '{ballads}')`, id)
	require.NoError(t, err)
	for _, s := range songs[:5] {
		addAction(t, db, id, s, "UNKNOWN")
	}
	for i := 0; i < 10; i++ { // RecommendTags shuffles: repeat so a leak would show
		_, d := callSingNow(t, db, memberCtx(id))
		got := songIDs(d["songs"])
		for _, s := range songs[:5] {
			assert.False(t, got[s])
		}
	}
}

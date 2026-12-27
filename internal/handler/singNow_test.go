package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/redis/go-redis/v9"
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

func callSingNowRDB(t *testing.T, db *sql.DB, rdb *redis.Client, id int64) map[string]any {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/sing-now", "")
	memberCtx(id)(c)
	SingNow(db, airec.Deps{DB: db, RDB: rdb})(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out struct{ Data map[string]any }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out.Data
}

func orderedIDs(list any) []int64 {
	out := []int64{}
	for _, s := range list.([]any) {
		out = append(out, int64(s.(map[string]any)["songId"].(float64)))
	}
	return out
}

func TestSingNowNothingYet(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSongs(t, db, 5)
	d := callSingNowRDB(t, db, nil, addTestMember(t, db))
	assert.Equal(t, true, d["needsTaste"])
	assert.Equal(t, []any{}, d["songs"])
	assert.Equal(t, []any{}, d["recent"])
}

func TestSingNowFromViewedSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	var other int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider) values ('o@b.c', 'kakao') returning member_id`).Scan(&other))
	ids := addSongs(t, db, 30)
	addAction(t, db, other, ids[9], "CLICK")
	for _, i := range []int{0, 1, 2, 3, 1, 4, 5} { // 곡2 is seen again after 곡4; 곡5 is 몰라요, 곡6 is deleted
		addAction(t, db, m, ids[i], "CLICK")
	}
	addAction(t, db, m, ids[4], "UNKNOWN")
	_, err := db.Exec(`update song_info set deleted_at = now() where song_info_id = $1`, ids[5])
	require.NoError(t, err)

	dead := redis.NewClient(&redis.Options{Addr: "localhost:1", MaxRetries: -1})
	d := callSingNowRDB(t, db, dead, m)
	assert.Equal(t, []int64{ids[1], ids[3], ids[2]}, orderedIDs(d["recent"]), "latest first, at most 3")
	assert.Equal(t, []any{"최근 본 곡"}, d["recent"].([]any)[0].(map[string]any)["reasons"])
	assert.Equal(t, false, d["needsTaste"])
	assert.Equal(t, "곡2와 비슷 · 남자 노래", d["basis"])
	assert.Len(t, d["songs"], 20)
	got := songIDs(d["songs"])
	for _, i := range []int{1, 2, 3, 4, 5} {
		assert.False(t, got[ids[i]], "곡%d is shown already, 몰라요 or deleted", i+1)
	}
}

func TestSingNowFromLastTag(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 60)
	_, err := db.Exec(`update song_info set band = true where song_info_id = any($1)`, ids[30:])
	require.NoError(t, err)
	saveLastTag(t.Context(), rdb, m, "band")

	d := callSingNowRDB(t, db, rdb, m)
	assert.Equal(t, false, d["needsTaste"])
	assert.Equal(t, "밴드 · 남자 노래", d["basis"])
	require.Len(t, d["songs"], 20)
	for _, s := range d["songs"].([]any) {
		assert.Equal(t, "밴드", s.(map[string]any)["reasons"].([]any)[0])
	}

	// with a viewed band song too: both kinds, one of each in turn, no song twice
	addAction(t, db, m, ids[0], "CLICK")
	addAction(t, db, m, ids[31], "CLICK")
	_, err = db.Exec(`insert into song_info (song_name, artist_name, artist_gender, song_number, band) values ('곡32', '가수31', '남성', 9999, true)`) // another number of a viewed song
	require.NoError(t, err)
	d = callSingNowRDB(t, db, rdb, m)
	assert.Equal(t, "곡32와 비슷 · 밴드 · 남자 노래", d["basis"])
	songs := d["songs"].([]any)
	require.Len(t, songs, 20)
	seen, tagged := map[string]bool{}, 0
	for i, s := range songs {
		song := s.(map[string]any)
		name := song["songName"].(string)
		assert.False(t, seen[name], name)
		seen[name] = true
		if rs := song["reasons"].([]any); len(rs) > 0 && rs[0] == "밴드" {
			tagged++
		} else if i%2 == 1 {
			t.Errorf("song %d should come from the genre", i)
		}
	}
	assert.False(t, seen["곡32"], "a viewed song must not come back under another number")
	assert.GreaterOrEqual(t, tagged, 10)
}

func TestSingNowLastTagWithoutSongs(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m := addTestMember(t, db)
	addSongs(t, db, 3)
	saveLastTag(t.Context(), rdb, m, "band")
	d := callSingNowRDB(t, db, rdb, m)
	assert.Equal(t, true, d["needsTaste"], "nothing found: still offer the taste card")
	assert.Equal(t, []any{}, d["songs"])
}

func TestSingNowTasteKeepsItsList(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 30)
	_, err := db.Exec(`update song_info set ballads = true where song_info_id = any($1)`, ids[:25])
	require.NoError(t, err)
	_, err = db.Exec(`insert into member_preference (member_id, tags) values ($1, '{ballads}')`, m)
	require.NoError(t, err)
	addAction(t, db, m, ids[29], "CLICK")
	saveLastTag(t.Context(), rdb, m, "band")
	d := callSingNowRDB(t, db, rdb, m)
	assert.Equal(t, []int64{ids[29]}, orderedIDs(d["recent"]))
	assert.Equal(t, "발라드 · 남자 노래", d["basis"])
	require.Len(t, d["songs"], 20)
	for _, s := range d["songs"].([]any) {
		assert.Equal(t, "발라드", s.(map[string]any)["reasons"].([]any)[0])
	}
}

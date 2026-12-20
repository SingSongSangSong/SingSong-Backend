package handler

import (
	"SingSong-Server/internal/airec"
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

func addSongs(t *testing.T, db *sql.DB, n int) []int64 {
	t.Helper()
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = addTestSong(t, db, i+1)
		// distinct artists for the artist cap; 남성 because memberCtx is a MALE member and the sing-gender filter drops unknown
		_, err := db.Exec(`update song_info set artist_name = $1, artist_gender = '남성' where song_info_id = $2`, fmt.Sprintf("가수%d", i), ids[i])
		require.NoError(t, err)
	}
	return ids
}

func addAction(t *testing.T, db *sql.DB, m, s int64, typ string) {
	t.Helper()
	_, err := db.Exec(`insert into member_action (member_id, song_info_id, action_type, action_score) values ($1,$2,$3,1)`, m, s, typ)
	require.NoError(t, err)
}

func callExplore(t *testing.T, h gin.HandlerFunc, m int64, params gin.Params) (int, map[string]any) {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/explore", "")
	memberCtx(m)(c)
	c.Params = params
	h(c)
	var out struct{ Data map[string]any }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return rec.Code, out.Data
}

func songIDs(list any) map[int64]bool {
	out := map[int64]bool{}
	for _, s := range list.([]any) {
		out[int64(s.(map[string]any)["songId"].(float64))] = true
	}
	return out
}

func TestExploreNewMemberPopular(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	addSongs(t, db, 30)
	female := addTestSong(t, db, 99)
	_, err := db.Exec(`update song_info set artist_name = '여가수', artist_gender = '여성', melon_likes = 1e9 where song_info_id = $1`, female)
	require.NoError(t, err)
	code, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "popular", d["seedKind"])
	assert.Len(t, d["next"], 20)
	assert.False(t, songIDs(d["next"])[female], "MALE member's sing gender filters out a female singer")
	assert.Equal(t, []any{}, d["sungToday"])
	assert.Equal(t, []any{}, d["keepLists"])
}

func TestExploreSungSeeds(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 30)
	addAction(t, db, m, ids[0], "SING")
	addAction(t, db, m, ids[1], "SING")
	_, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	assert.Equal(t, "sung", d["seedKind"])
	sung := d["sungToday"].([]any)
	require.Len(t, sung, 2)
	assert.Equal(t, true, sung[0].(map[string]any)["isSungToday"])
	assert.Equal(t, []any{}, sung[0].(map[string]any)["reasons"])
	next := songIDs(d["next"])
	assert.NotEmpty(t, next)
	assert.False(t, next[ids[0]] || next[ids[1]])
}

func TestExploreRecentSeeds(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 30)
	addAction(t, db, m, ids[0], "CLICK")
	_, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	assert.Equal(t, "recent", d["seedKind"])
	assert.False(t, songIDs(d["next"])[ids[0]])
}

func TestExploreTasteSeeds(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	for i := 1; i <= 25; i++ {
		_, err := db.Exec(`insert into song_info (song_name, artist_name, artist_gender, genre, tj_score, song_number, ballads) values ($1,$2,'남성','발라드',$3,$4,true)`,
			"곡"+string(rune('A'+i)), "가수"+string(rune('A'+i)), float64(i), 5000+i)
		require.NoError(t, err)
	}
	_, err := db.Exec(`insert into member_preference (member_id, tags) values ($1, '{ballads}')`, m)
	require.NoError(t, err)
	_, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	assert.Equal(t, "taste", d["seedKind"])
	assert.NotEmpty(t, d["next"])
}

func TestExploreKeepListRows(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 30)
	big, small := addKeepList(t, db, m, "큰"), addKeepList(t, db, m, "작은")
	for _, s := range ids[:3] {
		addKeepSongRow(t, db, big, s)
	}
	for _, s := range ids[3:5] {
		addKeepSongRow(t, db, small, s)
	}
	_, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	rows := d["keepLists"].([]any)
	require.Len(t, rows, 1)
	row := rows[0].(map[string]any)
	assert.Equal(t, float64(big), row["keepListId"])
	assert.Equal(t, "큰", row["name"])
	got := songIDs(row["songs"])
	assert.NotEmpty(t, got)
	assert.LessOrEqual(t, len(got), 10)
	for _, s := range ids[:3] {
		assert.False(t, got[s])
	}
}

func TestKeepListRecommend(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	var other int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('x@y.z', 'kakao', 'MALE', 1990) returning member_id`).Scan(&other))
	ids := addSongs(t, db, 30)
	kl := addKeepList(t, db, m, "내꺼")
	for _, s := range ids[:3] {
		addKeepSongRow(t, db, kl, s)
	}
	h := KeepListRecommend(db, airec.Deps{DB: db})
	code, d := callExplore(t, h, m, gin.Params{{Key: "keepListId", Value: itoa(kl)}})
	require.Equal(t, http.StatusOK, code)
	got := songIDs(d["songs"])
	assert.NotEmpty(t, got)
	assert.LessOrEqual(t, len(got), 20)
	for _, s := range ids[:3] {
		assert.False(t, got[s])
	}
	code, _ = callExplore(t, h, other, gin.Params{{Key: "keepListId", Value: itoa(kl)}})
	assert.Equal(t, http.StatusNotFound, code)
}

func TestKeepListRecommendSimilarFailureKeepsBase(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 30)
	kl := addKeepList(t, db, m, "내꺼")
	for _, s := range ids[:3] {
		addKeepSongRow(t, db, kl, s)
	}
	_, err := db.Exec(`drop table keep_list_report`) // only the public-list step reads it
	require.NoError(t, err)
	code, d := callExplore(t, KeepListRecommend(db, airec.Deps{DB: db}), m, gin.Params{{Key: "keepListId", Value: itoa(kl)}})
	require.Equal(t, http.StatusOK, code)
	assert.NotEmpty(t, d["songs"])
	assert.Equal(t, []any{}, d["playlists"])
}

func itoa(i int64) string { b, _ := json.Marshal(i); return string(b) }

func TestExploreTasteNoMatchStillFillsNext(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	addSongs(t, db, 30) // none tagged ballads
	_, err := db.Exec(`insert into member_preference (member_id, tags) values ($1, '{ballads}')`, m)
	require.NoError(t, err)
	_, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	assert.NotEmpty(t, d["next"])
}

func TestExploreSkipsUnknown(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 30)
	_, err := db.Exec(`update song_info set melon_likes = 1e9 where song_info_id = $1`, ids[0])
	require.NoError(t, err)
	_, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	require.True(t, songIDs(d["next"])[ids[0]], "precondition: the popular song is recommended")
	addAction(t, db, m, ids[0], "UNKNOWN")
	_, d = callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	assert.False(t, songIDs(d["next"])[ids[0]])
	assert.Len(t, d["next"], 20)
}

func TestKeepListRecommendSkipsUnknown(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 30)
	kl := addKeepList(t, db, m, "내꺼")
	for _, s := range ids[:3] {
		addKeepSongRow(t, db, kl, s)
	}
	_, err := db.Exec(`update song_info set melon_likes = 1e9 where song_info_id = $1`, ids[10])
	require.NoError(t, err)
	h := KeepListRecommend(db, airec.Deps{DB: db})
	params := gin.Params{{Key: "keepListId", Value: itoa(kl)}}
	_, d := callExplore(t, h, m, params)
	require.True(t, songIDs(d["songs"])[ids[10]], "precondition")
	addAction(t, db, m, ids[10], "UNKNOWN")
	_, d = callExplore(t, h, m, params)
	assert.False(t, songIDs(d["songs"])[ids[10]])
	assert.Len(t, d["songs"], 20)
	_, d = callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	for _, r := range d["keepLists"].([]any) {
		assert.False(t, songIDs(r.(map[string]any)["songs"])[ids[10]])
	}
}

// recFixture: viewer m owns a 발라드 list (3 songs); returns viewer, other owner, the viewer's list id and its params.
func recFixture(t *testing.T) (db *sql.DB, m, owner, mine int64, params gin.Params) {
	db = pkg.NewTestPG(t)
	m = addTestMember(t, db)
	owner = extraMember(t, db, 1)
	_, err := db.Exec(`update member set nickname = '이웃' where member_id = $1`, owner)
	require.NoError(t, err)
	addSongs(t, db, 30)
	mine = mkPublic(t, db, m, "내발라드", "발라드", 3, 0)
	return db, m, owner, mine, gin.Params{{Key: "keepListId", Value: itoa(mine)}}
}

func recommend(t *testing.T, db *sql.DB, m int64, params gin.Params) map[string]any {
	code, d := callExplore(t, KeepListRecommend(db, airec.Deps{DB: db}), m, params)
	require.Equal(t, http.StatusOK, code)
	return d
}

func addWeekly(t *testing.T, db *sql.DB, title, publishOn string) int64 {
	var id int64
	require.NoError(t, db.QueryRow(`insert into weekly_playlist (title, description, publish_on) values ($1,'소개',$2) returning weekly_playlist_id`, title, publishOn).Scan(&id))
	return id
}

func TestRecommendPlaylistsSimilarFirst(t *testing.T) {
	db, m, owner, _, params := recFixture(t)
	mkPublic(t, db, owner, "락", "락", 3, 0)
	ballad := mkPublic(t, db, owner, "발라드", "발라드", 3, 0)
	d := recommend(t, db, m, params)
	pl := d["playlists"].([]any)
	require.NotEmpty(t, pl)
	first := pl[0].(map[string]any)
	assert.Equal(t, "user", first["kind"])
	assert.EqualValues(t, ballad, first["id"])
	assert.Equal(t, "이웃", first["nickname"])
	assert.EqualValues(t, 3, first["songCount"])
	assert.Len(t, pl, 1, "the 락 list has no overlap")
}

func TestRecommendPlaylistsFallbackWeekly(t *testing.T) {
	db, m, owner, _, params := recFixture(t)
	mkPublic(t, db, owner, "락", "락", 3, 0)
	addWeekly(t, db, "옛", "2020-01-01")
	newest := addWeekly(t, db, "최신", "2020-02-01")
	addWeekly(t, db, "미래", "2999-01-01")
	pl := recommend(t, db, m, params)["playlists"].([]any)
	require.Len(t, pl, 1)
	assert.Equal(t, "weekly", pl[0].(map[string]any)["kind"])
	assert.EqualValues(t, newest, pl[0].(map[string]any)["id"])
}

func TestRecommendNoPlaylistsIsEmptyArray(t *testing.T) {
	db, m, _, _, params := recFixture(t)
	assert.Equal(t, []any{}, recommend(t, db, m, params)["playlists"])
}

func TestRecommendMixesD1(t *testing.T) {
	db, m, owner, _, params := recFixture(t)
	pub := mkPublic(t, db, owner, "발라드", "발라드", 3, 0)
	d1 := songIDs(mustSongs(t, db, pub))
	songs := recommend(t, db, m, params)["songs"].([]any)
	assert.LessOrEqual(t, len(songs), 20)
	var at []int
	for i, s := range songs {
		if r := s.(map[string]any)["reasons"].([]any); len(r) == 1 && r[0] == "비슷한 보관함에 많이 담긴 곡" {
			at = append(at, i)
			assert.True(t, d1[int64(s.(map[string]any)["songId"].(float64))])
		}
	}
	assert.Equal(t, []int{2, 5, 8}, at)
}

func mustSongs(t *testing.T, db *sql.DB, kl int64) []any {
	ids, err := keepListSongIDs(t.Context(), db, kl)
	require.NoError(t, err)
	out := []any{}
	for _, id := range ids {
		out = append(out, map[string]any{"songId": float64(id)})
	}
	return out
}

func TestRecommendD1SkipsUnknown(t *testing.T) {
	db, m, owner, _, params := recFixture(t)
	pub := mkPublic(t, db, owner, "발라드", "발라드", 3, 0)
	ids, err := keepListSongIDs(t.Context(), db, pub)
	require.NoError(t, err)
	addAction(t, db, m, ids[0], "UNKNOWN")
	songs := recommend(t, db, m, params)["songs"].([]any)
	assert.False(t, songIDs(songs)[ids[0]])
	assert.True(t, songIDs(songs)[ids[1]])
}

func TestExploreSungSimilarPerSong(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 30)
	for _, s := range ids[:7] { // 7 sung: only the 6 most recent get a row
		addAction(t, db, m, s, "SING")
		_, err := db.Exec(`update member_action set created_at = now() - make_interval(mins => $1) where member_id = $2 and song_info_id = $3`, 70-int(s-ids[0]), m, s)
		require.NoError(t, err)
	}
	_, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	rows := d["sungSimilar"].([]any)
	require.Len(t, rows, 6)
	sungIDs := map[int64]bool{}
	for _, s := range ids[:7] {
		sungIDs[s] = true
	}
	for i, r := range rows {
		row := r.(map[string]any)
		assert.Equal(t, float64(ids[6-i]), row["songId"], "most recently sung first")
		songs := songIDs(row["songs"])
		assert.NotEmpty(t, songs)
		assert.LessOrEqual(t, len(songs), 10)
		for id := range songs {
			assert.False(t, sungIDs[id], "a sung song never comes back")
		}
	}
	assert.Equal(t, "sung", d["seedKind"])
	assert.NotEmpty(t, d["next"], "the averaged list stays for the 전체 tab and old apps")
}

func TestExploreSungSimilarEmptyWithoutSung(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	addSongs(t, db, 30)
	_, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	assert.Equal(t, []any{}, d["sungSimilar"])
}

func TestExploreSungSimilarSkipsOtherNumbersOfSungSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	ids := addSongs(t, db, 30)
	var twin int64 // the second sung song under another karaoke number, the most popular song
	require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, artist_gender, song_number, tj_score, melon_likes)
		select song_name, artist_name, artist_gender, 9999, 100, 1e9 from song_info where song_info_id = $1 returning song_info_id`, ids[1]).Scan(&twin))
	addAction(t, db, m, ids[0], "SING")
	addAction(t, db, m, ids[1], "SING")
	_, d := callExplore(t, Explore(db, airec.Deps{DB: db}), m, nil)
	rows := d["sungSimilar"].([]any)
	require.NotEmpty(t, rows)
	for _, r := range rows {
		assert.False(t, songIDs(r.(map[string]any)["songs"])[twin], "a song sung today never comes back under another number")
	}
}

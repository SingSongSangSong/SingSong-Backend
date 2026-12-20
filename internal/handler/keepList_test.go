package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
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

func callList(t *testing.T, h gin.HandlerFunc, memberID int64, method, path, body string, params ...string) (int, map[string]any) {
	t.Helper()
	c, rec := pkg.NewTestGinContext(method, path, body)
	c.Set("memberId", memberID)
	for i := 0; i+1 < len(params); i += 2 {
		c.Params = append(c.Params, gin.Param{Key: params[i], Value: params[i+1]})
	}
	h(c)
	var out struct{ Data any }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	m, _ := out.Data.(map[string]any)
	if m == nil {
		m = map[string]any{"_": out.Data}
	}
	return rec.Code, m
}

func listItems(t *testing.T, db *sql.DB, m int64) []map[string]any {
	t.Helper()
	_, d := callList(t, ListKeepLists(db), m, "GET", "/v1/keep-lists", "")
	arr, _ := d["_"].([]any)
	out := []map[string]any{}
	for _, a := range arr {
		out = append(out, a.(map[string]any))
	}
	return out
}

func TestKeepListCRUD(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	items := listItems(t, db, m)
	require.Len(t, items, 1)
	assert.Equal(t, true, items[0]["isDefault"])
	rateKonos(t, db, m, 5)

	code, d := callList(t, CreateKeepList(db), m, "POST", "/v1/keep-lists", `{"name":"  회식  "}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "회식", d["name"])
	assert.Equal(t, false, d["isDefault"])
	id := int64(d["keepListId"].(float64))
	idStr := fmt.Sprint(id)

	for _, n := range []string{"", "   ", strings.Repeat("가", 21)} {
		code, _ = callList(t, CreateKeepList(db), m, "POST", "/v1/keep-lists", fmt.Sprintf(`{"name":%q}`, n))
		assert.Equal(t, http.StatusBadRequest, code)
	}

	code, d = callList(t, RenameKeepList(db), m, "PATCH", "/v1/keep-lists/"+idStr, `{"name":"회식2"}`, "keepListId", idStr)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "회식2", d["name"])
	items = listItems(t, db, m)
	require.Len(t, items, 2)
	assert.Equal(t, "회식2", items[1]["name"])

	def := fmt.Sprint(int64(items[0]["keepListId"].(float64)))
	code, _ = callList(t, DeleteKeepList(db), m, "DELETE", "/v1/keep-lists/"+def, "", "keepListId", def)
	assert.Equal(t, http.StatusBadRequest, code)

	s1 := addTestSong(t, db, 1)
	addKeepSongRow(t, db, id, s1)
	code, _ = callList(t, DeleteKeepList(db), m, "DELETE", "/v1/keep-lists/"+idStr, "", "keepListId", idStr)
	require.Equal(t, http.StatusOK, code)
	assert.Len(t, listItems(t, db, m), 1)
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from keep_song where keep_list_id=$1 and deleted_at is not null`, id).Scan(&n))
	assert.Equal(t, 1, n)
}

// rateKonos makes n open konos and rates each once as member m.
func rateKonos(t *testing.T, db *sql.DB, m int64, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		rate(t, db, m, addKono(t, db, fmt.Sprintf("코노%d", i), 37.5, 127, true, false), map[string]any{"mic": 2}, "0 day")
	}
}

func TestKeepListSlotsRule(t *testing.T) {
	for rated, want := range map[int]int{0: 1, 4: 1, 5: 2, 9: 2, 10: 3} {
		assert.Equal(t, want, keepListSlots(rated), "rated %d", rated)
	}
}

func TestKeepListLimitByKonoRatings(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	var other int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('other@test.com', 'kakao', 'MALE', 1990) returning member_id`).Scan(&other))
	rateKonos(t, db, other, 5) // someone else's ratings never count

	code, d := callList(t, CreateKeepList(db), m, "POST", "/v1/keep-lists", `{"name":"둘째"}`)
	require.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, float64(1), d["allowed"])
	assert.Equal(t, float64(5), d["nextSlotIn"])

	rateKonos(t, db, m, 5)
	code, d = callList(t, CreateKeepList(db), m, "POST", "/v1/keep-lists", `{"name":"둘째"}`)
	require.Equal(t, http.StatusOK, code)
	second := fmt.Sprint(int64(d["keepListId"].(float64)))
	code, _ = callList(t, CreateKeepList(db), m, "POST", "/v1/keep-lists", `{"name":"셋째"}`)
	assert.Equal(t, http.StatusBadRequest, code)

	// a deleted list frees its slot
	code, _ = callList(t, DeleteKeepList(db), m, "DELETE", "/v1/keep-lists/"+second, "", "keepListId", second)
	require.Equal(t, http.StatusOK, code)
	code, _ = callList(t, CreateKeepList(db), m, "POST", "/v1/keep-lists", `{"name":"셋째"}`)
	assert.Equal(t, http.StatusOK, code)
}

func TestKeepListOverLimitKeepsLists(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	for i := 0; i < 30; i++ { // made under the old 30 cap
		addKeepList(t, db, m, fmt.Sprintf("L%d", i))
	}
	code, _ := callList(t, CreateKeepList(db), m, "POST", "/v1/keep-lists", `{"name":"31"}`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Len(t, listItems(t, db, m), 30)
}

func TestKeepListSlotsEndpoint(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	rateKonos(t, db, m, 7)
	code, d := callList(t, GetKeepListSlots(db), m, "GET", "/v1/keep-lists/slots", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, map[string]any{"used": float64(1), "allowed": float64(2), "ratedKonos": float64(7), "konosPerSlot": float64(5), "nextSlotIn": float64(3)}, d)
}

func TestKeepListOthers404(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	var other int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('other@test.com', 'kakao', 'MALE', 1990) returning member_id`).Scan(&other))
	theirs := addKeepList(t, db, other, "남")
	s1 := addTestSong(t, db, 1)
	id := fmt.Sprint(theirs)
	body := fmt.Sprintf(`{"name":"x","songIds":[%d]}`, s1)
	for name, h := range map[string]struct {
		h      gin.HandlerFunc
		method string
	}{
		"rename": {RenameKeepList(db), "PATCH"}, "delete": {DeleteKeepList(db), "DELETE"},
		"songs": {GetKeepListSongs(db), "GET"}, "add": {AddKeepListSongs(db), "POST"}, "remove": {RemoveKeepListSongs(db), "DELETE"},
	} {
		code, _ := callList(t, h.h, m, h.method, "/v1/keep-lists/"+id, body, "keepListId", id)
		assert.Equal(t, http.StatusNotFound, code, name)
	}
	assert.Empty(t, keepSongIDs(t, db, theirs))
}

func TestKeepListSongsMultiList(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	a := addKeepList(t, db, m, "A")
	b := addKeepList(t, db, m, "B")
	s1 := addTestSong(t, db, 1)
	_, err := db.Exec(`update song_info set album='cover1' where song_info_id=$1`, s1)
	require.NoError(t, err)
	as, bs := fmt.Sprint(a), fmt.Sprint(b)
	body := fmt.Sprintf(`{"songIds":[%d]}`, s1)

	for _, l := range []string{as, bs, bs} {
		code, _ := callList(t, AddKeepListSongs(db), m, "POST", "/v1/keep-lists/"+l+"/songs", body, "keepListId", l)
		require.Equal(t, http.StatusOK, code)
	}
	assert.Equal(t, []int64{s1}, keepSongIDs(t, db, b))

	code, _ := callList(t, AddKeepListSongs(db), m, "POST", "/x", `{"songIds":[999999999]}`, "keepListId", bs)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = callList(t, AddKeepListSongs(db), m, "POST", "/x", `{"songIds":[]}`, "keepListId", bs)
	assert.Equal(t, http.StatusBadRequest, code)

	s1s := fmt.Sprint(s1)
	_, d := callList(t, SongKeepLists(db), m, "GET", "/v1/songs/"+s1s+"/keep-lists", "", "songId", s1s)
	assert.Equal(t, []any{float64(a), float64(b)}, d["keepListIds"])

	_, d = callList(t, GetKeepListSongs(db), m, "GET", "/x?filter=recent", "", "keepListId", bs)
	songs := d["songs"].([]any)
	require.Len(t, songs, 1)
	assert.Equal(t, float64(s1), songs[0].(map[string]any)["songId"])

	for _, it := range listItems(t, db, m) {
		if int64(it["keepListId"].(float64)) == b {
			assert.Equal(t, float64(1), it["songCount"])
			assert.Equal(t, []any{"cover1"}, it["covers"])
		}
	}

	code, _ = callList(t, RemoveKeepListSongs(db), m, "DELETE", "/x", body, "keepListId", as)
	require.Equal(t, http.StatusOK, code)
	set, err := keptSongSet(context.Background(), db, m)
	require.NoError(t, err)
	assert.True(t, set[s1])
	code, _ = callList(t, RemoveKeepListSongs(db), m, "DELETE", "/x", body, "keepListId", bs)
	require.Equal(t, http.StatusOK, code)
	set, _ = keptSongSet(context.Background(), db, m)
	assert.False(t, set[s1])
}

func TestListNewSongsTwoKeepLists(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	s := addTestSong(t, db, 1)
	addKeepList(t, db, m, "A")
	b := addKeepList(t, db, m, "B")
	addKeepSongRow(t, db, b, s)
	code, data := callKeep(t, ListNewSongs(db), m, "GET", "/songs/new", "")
	require.Equal(t, http.StatusOK, code)
	songs := data["songs"].([]any)
	require.Len(t, songs, 1)
	assert.Equal(t, true, songs[0].(map[string]any)["isKeep"])
}

func TestCreateKeepListFirstCreatesDefault(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	rateKonos(t, db, m, 5)
	code, _ := callKeep(t, CreateKeepList(db), m, "POST", "/keep-lists", `{"name":"회식"}`)
	require.Equal(t, http.StatusOK, code)
	items := listItems(t, db, m)
	require.Len(t, items, 2)
	assert.Equal(t, true, items[0]["isDefault"])
	assert.NotEqual(t, "회식", items[0]["name"])
	assert.Equal(t, "회식", items[1]["name"])
}

func addGuestMember(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var g int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('guest@test.com', 'Anonymous', 'MALE', 1990) returning member_id`).Scan(&g))
	return g
}

func dbIsPublic(t *testing.T, db *sql.DB, id int64) bool {
	t.Helper()
	var p bool
	require.NoError(t, db.QueryRow(`select is_public from keep_list where keep_list_id=$1`, id).Scan(&p))
	return p
}

func TestCreateKeepListPublic(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	rateKonos(t, db, m, 10)
	code, d := callList(t, CreateKeepList(db), m, "POST", "/v1/keep-lists", `{"name":"회식","isPublic":true}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, d["isPublic"])
	assert.True(t, dbIsPublic(t, db, int64(d["keepListId"].(float64))))

	code, d = callList(t, CreateKeepList(db), m, "POST", "/v1/keep-lists", `{"name":"옛앱"}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, false, d["isPublic"])
}

func TestPatchOnlyPublic(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	id := addKeepList(t, db, m, "원래")
	s := fmt.Sprint(id)
	code, d := callList(t, RenameKeepList(db), m, "PATCH", "/v1/keep-lists/"+s, `{"isPublic":true}`, "keepListId", s)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "원래", d["name"])
	assert.Equal(t, true, d["isPublic"])
	assert.True(t, dbIsPublic(t, db, id))

	// name only (old app) leaves isPublic alone
	code, d = callList(t, RenameKeepList(db), m, "PATCH", "/v1/keep-lists/"+s, `{"name":"바뀜"}`, "keepListId", s)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "바뀜", d["name"])
	assert.Equal(t, true, d["isPublic"])
}

func TestPatchEmpty400(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	id := addKeepList(t, db, m, "원래")
	s := fmt.Sprint(id)
	c, rec := pkg.NewTestGinContext("PATCH", "/v1/keep-lists/"+s, `{}`)
	c.Set("memberId", m)
	c.Params = gin.Params{{Key: "keepListId", Value: s}}
	RenameKeepList(db)(c)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "nothing to update")

	// present-but-empty name fails validation even with isPublic; nothing changes
	code, _ := callList(t, RenameKeepList(db), m, "PATCH", "/v1/keep-lists/"+s, `{"name":"","isPublic":true}`, "keepListId", s)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.False(t, dbIsPublic(t, db, id))
	var name string
	require.NoError(t, db.QueryRow(`select keep_name from keep_list where keep_list_id=$1`, id).Scan(&name))
	assert.Equal(t, "원래", name)

	code, d := callList(t, RenameKeepList(db), m, "PATCH", "/v1/keep-lists/"+s, `{"name":"x","isPublic":true}`, "keepListId", s)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "x", d["name"])
	assert.Equal(t, true, d["isPublic"])
}

func TestGuestCannotPublish(t *testing.T) {
	db := pkg.NewTestPG(t)
	g := addGuestMember(t, db)
	code, _ := callList(t, CreateKeepList(db), g, "POST", "/v1/keep-lists", `{"name":"회식","isPublic":true}`)
	assert.Equal(t, http.StatusForbidden, code)
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from keep_list where keep_name='회식'`).Scan(&n))
	assert.Zero(t, n)

	id := addKeepList(t, db, g, "내것")
	s := fmt.Sprint(id)
	code, _ = callList(t, RenameKeepList(db), g, "PATCH", "/v1/keep-lists/"+s, `{"isPublic":true}`, "keepListId", s)
	assert.Equal(t, http.StatusForbidden, code)
	assert.False(t, dbIsPublic(t, db, id))
}

func TestListShowsIsPublic(t *testing.T) {
	db, a, _, _, _ := publicFixture(t)
	items := listItems(t, db, a)
	require.Len(t, items, 2)
	assert.Equal(t, true, items[0]["isPublic"])
	assert.Equal(t, false, items[1]["isPublic"])
}

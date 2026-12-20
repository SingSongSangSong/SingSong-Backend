package handler

import (
	"database/sql"
	"fmt"
	"net/http"
	"testing"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 회원 A(곡 3개짜리 보관함 둘, 하나만 공개)와 다른 회원 B를 만든다.
func publicFixture(t *testing.T) (db *sql.DB, a, b, pub, priv int64) {
	t.Helper()
	db = pkg.NewTestPG(t)
	a = addTestMember(t, db)
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('b@test.com', 'kakao', 'MALE', 1990) returning member_id`).Scan(&b))
	_, err := db.Exec(`update member set nickname = $2 where member_id = $1`, a, "에이")
	require.NoError(t, err)
	pub = addKeepList(t, db, a, "공개")
	priv = addKeepList(t, db, a, "비공개")
	for n := 1; n <= 3; n++ {
		s := addTestSong(t, db, n)
		addKeepSongRow(t, db, pub, s)
		addKeepSongRow(t, db, priv, s)
	}
	_, err = db.Exec(`update keep_list set is_public = true where keep_list_id = $1`, pub)
	require.NoError(t, err)
	return
}

func TestStoryShowsOnlyPublic(t *testing.T) {
	db, _, b, pub, _ := publicFixture(t)
	code, data := callKeep(t, GetKeepForStory(db), b, "GET", "/v1/keep/story", "")
	require.Equal(t, http.StatusOK, code)
	lists, _ := data["keepLists"].([]any)
	require.Len(t, lists, 1)
	assert.EqualValues(t, pub, lists[0].(map[string]any)["keepListId"])
}

func TestStorySongsHidePrivate(t *testing.T) {
	db, a, b, pub, priv := publicFixture(t)
	id := fmt.Sprint(priv)
	code, _ := callList(t, GetSongsFromKeepInStory(db), b, "GET", "/v1/keep/"+id, "", "keepListId", id)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = callList(t, GetSongsFromKeepInStory(db), a, "GET", "/v1/keep/"+id, "", "keepListId", id)
	assert.Equal(t, http.StatusOK, code, "owner reads own private list")
	id = fmt.Sprint(pub)
	code, _ = callList(t, GetSongsFromKeepInStory(db), b, "GET", "/v1/keep/"+id, "", "keepListId", id)
	assert.Equal(t, http.StatusOK, code)
}

func TestLikeRejectsPrivate(t *testing.T) {
	db, _, b, pub, priv := publicFixture(t)
	id := fmt.Sprint(priv)
	code, _ := callList(t, KeepListLike(db), b, "POST", "/v1/keep/"+id+"/like", "", "keepListId", id)
	assert.Equal(t, http.StatusNotFound, code)
	var likes, n int
	require.NoError(t, db.QueryRow(`select coalesce(likes,0) from keep_list where keep_list_id=$1`, priv).Scan(&likes))
	require.NoError(t, db.QueryRow(`select count(*) from keep_list_like`).Scan(&n))
	assert.Zero(t, likes)
	assert.Zero(t, n)

	id = fmt.Sprint(pub)
	code, _ = callList(t, KeepListLike(db), b, "POST", "/v1/keep/"+id+"/like", "", "keepListId", id)
	assert.Equal(t, http.StatusOK, code)
}

func TestLikeRejectsGuest(t *testing.T) {
	db, _, _, pub, _ := publicFixture(t)
	var g int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('g@test.com', 'Anonymous', 'MALE', 1990) returning member_id`).Scan(&g))
	id := fmt.Sprint(pub)
	code, _ := callList(t, KeepListLike(db), g, "POST", "/v1/keep/"+id+"/like", "", "keepListId", id)
	assert.Equal(t, http.StatusForbidden, code)
}

func TestSubscribeRejectsPrivate(t *testing.T) {
	db, _, b, _, priv := publicFixture(t)
	id := fmt.Sprint(priv)
	code, _ := callList(t, SubscribeKeep(db), b, "POST", "/v1/keep/"+id+"/subscribe", "", "keepListId", id)
	assert.Equal(t, http.StatusNotFound, code)
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from keep_list_subscribe`).Scan(&n))
	assert.Zero(t, n)
}

func TestSubscribedHidesPrivate(t *testing.T) {
	db, _, b, pub, _ := publicFixture(t)
	id := fmt.Sprint(pub)
	code, _ := callList(t, SubscribeKeep(db), b, "POST", "/v1/keep/"+id+"/subscribe", "", "keepListId", id)
	require.Equal(t, http.StatusOK, code)
	_, data := callKeep(t, GetSubscribedKeeps(db), b, "GET", "/v1/keep/subscribe", "")
	assert.Len(t, data["_"], 1)
	_, err := db.Exec(`update keep_list set is_public = false where keep_list_id = $1`, pub)
	require.NoError(t, err)
	_, data = callKeep(t, GetSubscribedKeeps(db), b, "GET", "/v1/keep/subscribe", "")
	assert.Empty(t, data["_"])
}

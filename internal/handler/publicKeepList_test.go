package handler

import (
	"context"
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

func TestPublicKeepListsFilter(t *testing.T) {
	db, a, b, pub, _ := publicFixture(t) // viewer is b; a's public list qualifies
	ctx := context.Background()
	next := 100
	mk := func(owner int64, name string, songs int, public bool) int64 {
		id := addKeepList(t, db, owner, name)
		for n := 0; n < songs; n++ {
			next++
			addKeepSongRow(t, db, id, addTestSong(t, db, next))
		}
		_, err := db.Exec(`update keep_list set is_public = $2 where keep_list_id = $1`, id, public)
		require.NoError(t, err)
		return id
	}
	var c int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('c@test.com', 'kakao', 'MALE', 1990) returning member_id`).Scan(&c))
	mk(a, "두곡", 2, true)
	mk(b, "내것", 3, true)
	mk(c, "차단", 3, true)
	reported := mk(a, "신고", 3, true)
	deleted := mk(a, "삭제", 3, true)
	_, err := db.Exec(`insert into blacklist (blocker_member_id, blocked_member_id) values ($1,$2)`, b, c)
	require.NoError(t, err)
	_, err = db.Exec(`insert into keep_list_report (keep_list_id, reporter_member_id) values ($1,$2)`, reported, b)
	require.NoError(t, err)
	_, err = db.Exec(`update keep_list set deleted_at = now() where keep_list_id = $1`, deleted)
	require.NoError(t, err)

	got, err := publicKeepLists(ctx, db, b)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, pub, got[0].KeepListID)
	assert.Equal(t, "에이", got[0].Nickname)
	assert.Equal(t, 3, got[0].SongCount)
	assert.Equal(t, 0, got[0].Likes)
	assert.False(t, got[0].Liked)
	_, err = db.Exec(`insert into keep_list_like (member_id, keep_list_id) values ($1,$2)`, b, pub)
	require.NoError(t, err)
	_, err = db.Exec(`update song_info set album = 'al' || song_info_id where song_info_id in (select song_info_id from keep_song where keep_list_id = $1)`, pub)
	require.NoError(t, err)
	got, err = publicKeepLists(ctx, db, b)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, 1, got[0].Likes)
	assert.True(t, got[0].Liked)
	assert.Len(t, got[0].Covers, 3)

	_, err = db.Exec(`update keep_song set deleted_at = now() where keep_song_id = (select min(keep_song_id) from keep_song where keep_list_id = $1)`, pub)
	require.NoError(t, err)
	got, err = publicKeepLists(ctx, db, b)
	require.NoError(t, err)
	assert.Empty(t, got, "2 live songs left")

	prof, err := keepListProfiles(ctx, db, []int64{pub})
	require.NoError(t, err)
	assert.Contains(t, prof, pub)
}

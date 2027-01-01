package handler

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"SingSong-Server/internal/pkg"

	"github.com/redis/go-redis/v9"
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

// mkPublic makes a public list owned by owner with n songs of the given genre; likes are fake members' likes.
func mkPublic(t *testing.T, db *sql.DB, owner int64, name, genre string, n, likes int) int64 {
	t.Helper()
	id := addKeepList(t, db, owner, name)
	for i := 0; i < n; i++ {
		var s int64
		require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, song_number, genre) values ($1,'가수',$2,$3) returning song_info_id`,
			fmt.Sprintf("%s%d", name, i), 100000+int(id)*100+i, genre).Scan(&s))
		addKeepSongRow(t, db, id, s)
	}
	_, err := db.Exec(`update keep_list set is_public = true where keep_list_id = $1`, id)
	require.NoError(t, err)
	for i := 0; i < likes; i++ {
		var m int64
		require.NoError(t, db.QueryRow(`insert into member (email, provider) values ($1, 'kakao') returning member_id`, fmt.Sprintf("l%d_%d@t.c", id, i)).Scan(&m))
		_, err = db.Exec(`insert into keep_list_like (member_id, keep_list_id) values ($1,$2)`, m, id)
		require.NoError(t, err)
	}
	return id
}

func browseIDs(t *testing.T, db *sql.DB, viewer int64, query string) ([]int64, any) {
	t.Helper()
	code, d := callKeep(t, BrowsePublicKeepLists(db), viewer, "GET", "/v1/keep-lists/public"+query, "")
	require.Equal(t, http.StatusOK, code)
	arr, _ := d["lists"].([]any)
	ids := []int64{}
	for _, a := range arr {
		ids = append(ids, int64(a.(map[string]any)["keepListId"].(float64)))
	}
	return ids, d["nextOffset"]
}

func browseViewer(t *testing.T, db *sql.DB) int64 {
	var v int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('v@test.com', 'kakao', 'MALE', 1990) returning member_id`).Scan(&v))
	return v
}

func TestBrowsePopularOrder(t *testing.T) {
	db := pkg.NewTestPG(t)
	o, v := addTestMember(t, db), browseViewer(t, db)
	old := mkPublic(t, db, o, "옛", "발라드", 3, 1)
	hot := mkPublic(t, db, o, "인기", "발라드", 3, 2)
	tie := mkPublic(t, db, o, "동률", "발라드", 3, 1) // newer than old, same likes
	ids, next := browseIDs(t, db, v, "?sort=popular")
	assert.Equal(t, []int64{hot, tie, old}, ids)
	assert.Nil(t, next)
}

func TestBrowseSimilarOrder(t *testing.T) {
	db := pkg.NewTestPG(t)
	o, v := addTestMember(t, db), browseViewer(t, db)
	rock := mkPublic(t, db, o, "락", "락", 3, 5)
	ballad := mkPublic(t, db, o, "발라드", "발라드", 3, 0)
	mine := mkPublic(t, db, v, "내것", "발라드", 3, 0) // viewer's own songs drive the profile
	_ = mine
	ids, _ := browseIDs(t, db, v, "?sort=similar")
	assert.Equal(t, []int64{ballad, rock}, ids)
	ids, _ = browseIDs(t, db, v, "?sort=popular")
	assert.Equal(t, []int64{rock, ballad}, ids)
}

func TestBrowseSimilarFallsBackToPopular(t *testing.T) {
	db := pkg.NewTestPG(t)
	o, v := addTestMember(t, db), browseViewer(t, db)
	few := mkPublic(t, db, o, "적음", "발라드", 3, 0)
	many := mkPublic(t, db, o, "많음", "락", 3, 2)
	ids, _ := browseIDs(t, db, v, "") // default sort is similar
	assert.Equal(t, []int64{many, few}, ids)
}

func TestBrowsePaging(t *testing.T) {
	db := pkg.NewTestPG(t)
	o, v := addTestMember(t, db), browseViewer(t, db)
	for i := 0; i < 25; i++ {
		mkPublic(t, db, o, fmt.Sprintf("p%d", i), "발라드", 3, 0)
	}
	ids, next := browseIDs(t, db, v, "?sort=popular")
	assert.Len(t, ids, 20)
	assert.EqualValues(t, 20, next)
	ids2, next := browseIDs(t, db, v, "?sort=popular&offset=20")
	assert.Len(t, ids2, 5)
	assert.Nil(t, next)
	assert.NotContains(t, ids, ids2[0])
	code, _ := callKeep(t, BrowsePublicKeepLists(db), v, "GET", "/v1/keep-lists/public?sort=bad", "")
	assert.Equal(t, http.StatusBadRequest, code)
}

func publicSongs(t *testing.T, db *sql.DB, viewer, id int64) (int, map[string]any) {
	s := fmt.Sprint(id)
	return callList(t, GetPublicKeepListSongs(db), viewer, "GET", "/v1/keep-lists/public/"+s+"/songs", "", "keepListId", s)
}

func TestPublicSongs404ForPrivate(t *testing.T) {
	db, a, b, pub, priv := publicFixture(t)
	_, missing := publicSongs(t, db, b, 999999)
	code, body := publicSongs(t, db, b, priv)
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, missing, body)
	code, _ = publicSongs(t, db, a, pub) // own list
	assert.Equal(t, http.StatusNotFound, code)
	_, err := db.Exec(`insert into keep_list_report (keep_list_id, reporter_member_id) values ($1,$2)`, pub, b)
	require.NoError(t, err)
	code, _ = publicSongs(t, db, b, pub)
	assert.Equal(t, http.StatusNotFound, code)
	_, err = db.Exec(`delete from keep_list_report`)
	require.NoError(t, err)
	_, err = db.Exec(`insert into blacklist (blocker_member_id, blocked_member_id) values ($1,$2)`, b, a)
	require.NoError(t, err)
	code, _ = publicSongs(t, db, b, pub)
	assert.Equal(t, http.StatusNotFound, code)
}

func TestPublicSongsReturnsList(t *testing.T) {
	db, _, b, pub, _ := publicFixture(t)
	code, d := publicSongs(t, db, b, pub)
	require.Equal(t, http.StatusOK, code)
	list := d["list"].(map[string]any)
	assert.Equal(t, "에이", list["nickname"])
	assert.EqualValues(t, pub, list["keepListId"])
	assert.Len(t, d["songs"], 3)
}

func reportList(t *testing.T, db *sql.DB, reporter, id int64, body string) (int, map[string]any) {
	s := fmt.Sprint(id)
	return callList(t, ReportPublicKeepList(db), reporter, "POST", "/v1/keep-lists/public/"+s+"/report", body, "keepListId", s)
}

func extraMember(t *testing.T, db *sql.DB, n int) int64 {
	var m int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ($1, 'kakao', 'MALE', 1990) returning member_id`, fmt.Sprintf("r%d@test.com", n)).Scan(&m))
	return m
}

func isPublic(t *testing.T, db *sql.DB, id int64) (p bool) {
	require.NoError(t, db.QueryRow(`select is_public from keep_list where keep_list_id = $1`, id).Scan(&p))
	return
}

func TestReportHidesForReporter(t *testing.T) {
	db, _, b, pub, _ := publicFixture(t)
	c := extraMember(t, db, 1)
	code, d := reportList(t, db, b, pub, `{"reason":"스팸"}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, d["hidden"])
	ids, _ := browseIDs(t, db, b, "?sort=popular")
	assert.NotContains(t, ids, pub)
	ids, _ = browseIDs(t, db, c, "?sort=popular")
	assert.Contains(t, ids, pub)
}

func TestReportThreeMakesPrivate(t *testing.T) {
	db, _, b, pub, _ := publicFixture(t)
	for i, m := range []int64{b, extraMember(t, db, 1), extraMember(t, db, 2)} {
		assert.True(t, isPublic(t, db, pub), "before report %d", i)
		code, _ := reportList(t, db, m, pub, `{}`)
		require.Equal(t, http.StatusOK, code)
	}
	assert.False(t, isPublic(t, db, pub))
}

func TestReportTwiceCountsOnce(t *testing.T) {
	db, _, b, pub, _ := publicFixture(t)
	code, _ := reportList(t, db, b, pub, `{}`)
	require.Equal(t, http.StatusOK, code)
	code, _ = reportList(t, db, b, pub, `{}`)
	assert.Equal(t, http.StatusNotFound, code)
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from keep_list_report where keep_list_id = $1`, pub).Scan(&n))
	assert.Equal(t, 1, n)
}

func TestRepublishThenOneReport(t *testing.T) {
	db, a, b, pub, _ := publicFixture(t)
	for _, m := range []int64{b, extraMember(t, db, 1), extraMember(t, db, 2)} {
		reportList(t, db, m, pub, `{}`)
	}
	require.False(t, isPublic(t, db, pub))
	s := fmt.Sprint(pub)
	code, _ := callList(t, RenameKeepList(db), a, "PATCH", "/v1/keep-lists/"+s, `{"isPublic":true}`, "keepListId", s)
	require.Equal(t, http.StatusOK, code)
	require.True(t, isPublic(t, db, pub))
	code, _ = reportList(t, db, extraMember(t, db, 3), pub, `{}`)
	require.Equal(t, http.StatusOK, code)
	assert.False(t, isPublic(t, db, pub))
}

func TestReportRejectsGuestAndMissing(t *testing.T) {
	db, _, b, pub, priv := publicFixture(t)
	code, _ := reportList(t, db, addGuestMember(t, db), pub, `{}`)
	assert.Equal(t, http.StatusForbidden, code)
	code, _ = reportList(t, db, b, priv, `{}`)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = reportList(t, db, b, 999999, `{}`)
	assert.Equal(t, http.StatusNotFound, code)
}

func TestReportLongReasonTruncated(t *testing.T) {
	db, _, b, pub, _ := publicFixture(t)
	code, _ := reportList(t, db, b, pub, `{"reason":"`+strings.Repeat("가", 300)+`"}`)
	require.Equal(t, http.StatusOK, code)
	var n int
	require.NoError(t, db.QueryRow(`select char_length(reason) from keep_list_report`).Scan(&n))
	assert.Equal(t, 255, n)
}

func TestLikeRejectsOwnReportedAndBlocked(t *testing.T) {
	db, a, b, pub, _ := publicFixture(t)
	id := fmt.Sprint(pub)
	like := func(m int64) int {
		code, _ := callList(t, KeepListLike(db), m, "POST", "/v1/keep/"+id+"/like", "", "keepListId", id)
		return code
	}
	assert.Equal(t, http.StatusNotFound, like(a), "own list")
	_, err := db.Exec(`insert into keep_list_report (keep_list_id, reporter_member_id) values ($1,$2)`, pub, b)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, like(b), "reported by viewer")
	c := extraMember(t, db, 2)
	_, err = db.Exec(`insert into blacklist (blocker_member_id, blocked_member_id) values ($1,$2)`, c, a)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, like(c), "owner blocked")
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from keep_list_like`).Scan(&n))
	assert.Zero(t, n)
}

func TestWithdrawHidesPublicLists(t *testing.T) {
	db, a, b, pub, _ := publicFixture(t)
	ids, _ := browseIDs(t, db, b, "?sort=popular")
	require.Contains(t, ids, pub, "precondition")
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"}) // unreachable: the redis step errors after the DB work
	callKeep(t, Withdraw(db, rdb, nil), a, "POST", "/v1/member/withdraw", `{"refreshToken":"x"}`)
	ids, _ = browseIDs(t, db, b, "?sort=popular")
	assert.NotContains(t, ids, pub)
	assert.False(t, isPublic(t, db, pub))
}

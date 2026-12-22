package handler

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addRequestLink(t *testing.T, db *sql.DB, memberID int64, code, name string) {
	t.Helper()
	_, err := db.Exec(`insert into song_request_link (member_id, code, display_name) values ($1, $2, $3)`, memberID, code, name)
	require.NoError(t, err)
}

// addRequestRow: ageDays일 전에 온 안 부른 신청 한 줄.
func addRequestRow(t *testing.T, db *sql.DB, memberID, songID int64, nickname, sender string, ageDays float64) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into song_request (member_id, song_info_id, nickname, sender_key, created_at)
		values ($1, $2, $3, $4, now() - $5 * interval '1 day') returning song_request_id`, memberID, songID, nickname, sender, ageDays).Scan(&id))
	return id
}

func countRows(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from `+q, args...).Scan(&n))
	return n
}

func TestCleanName(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{" 민수 ", "민수", true},
		{"   ", "", true},
		{"가나다라마바사아", "가나다라마바사아", true},
		{"가나다라마바사아자", "", false},
		{"a\u202eb\n", "ab", true},
		{"👨‍👩‍👧", "👨‍👩‍👧", true},
		{"\u3164\u3164", "", true}, // 투명 닉네임
		{"\u200d", "", true},
		{"\u2800\uffa0\u115f\u1160", "", true},
	} {
		got, ok := cleanName(tc.in)
		assert.Equal(t, tc.ok, ok, "%q", tc.in)
		assert.Equal(t, tc.want, got, "%q", tc.in)
	}
}

func TestNewRequestCode(t *testing.T) {
	seen, re := map[string]bool{}, regexp.MustCompile(`^[0-9A-Za-z]{8}$`)
	for i := 0; i < 1000; i++ {
		c := newRequestCode()
		require.Regexp(t, re, c)
		require.False(t, seen[c], c)
		seen[c] = true
	}
}

func TestSongRequestLinkPut(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := insMember(t, db, "m@t.com", "KAKAO", "선우")
	guest := insMember(t, db, "g@t.com", "Anonymous", "Anonymous")
	put := func(id int64, body string) (int, map[string]any) {
		return callKeep(t, SongRequestLinkPut(db), id, "PUT", "/", body)
	}

	code, _ := put(me, `{"isOpen":false}`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = put(guest, `{"displayName":"게스트"}`)
	assert.Equal(t, http.StatusForbidden, code)
	require.Zero(t, countRows(t, db, "song_request_link"))

	code, d := put(me, `{"displayName":" 선우 "}`)
	require.Equal(t, http.StatusOK, code)
	var stored string
	require.NoError(t, db.QueryRow(`select code from song_request_link where member_id = $1`, me).Scan(&stored))
	want := map[string]any{"url": songRequestBase + stored, "displayName": "선우", "isOpen": true}
	assert.Equal(t, want, d)

	_, d = put(me, `{"isOpen":false}`)
	want["isOpen"] = false
	assert.Equal(t, want, d)
	_, d = put(me, `{"displayName":"선"}`)
	want["displayName"] = "선"
	assert.Equal(t, want, d, "code and isOpen stay")

	for _, body := range []string{`{"displayName":" "}`, `{"displayName":"가나다라마바사아자"}`, `{`, `{}`} {
		code, _ = put(me, body)
		assert.Equal(t, http.StatusBadRequest, code, body)
	}
	assert.Equal(t, 1, countRows(t, db, "song_request_link where display_name = '선'"))
}

func TestSongRequestLinkRotate(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := insMember(t, db, "m@t.com", "KAKAO", "선우")
	code, _ := callKeep(t, SongRequestLinkRotate(db), me, "POST", "/", "")
	assert.Equal(t, http.StatusNotFound, code)

	addRequestLink(t, db, me, "OldCode1", "선우")
	_, err := db.Exec(`update song_request_link set is_open = false, view_count = 7`)
	require.NoError(t, err)
	code, d := callKeep(t, SongRequestLinkRotate(db), me, "POST", "/", "")
	require.Equal(t, http.StatusOK, code)
	assert.NotEqual(t, songRequestBase+"OldCode1", d["url"])
	assert.Equal(t, "선우", d["displayName"])
	assert.Equal(t, 1, countRows(t, db, "song_request_link where not is_open and view_count = 7 and code <> 'OldCode1'"))
}

func TestWithdrawDeletesSongRequests(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	me, other := insMember(t, db, "m@t.com", "KAKAO", "선우"), insMember(t, db, "o@t.com", "KAKAO", "지은")
	song := insSong(t, db)
	for _, m := range []struct {
		id   int64
		code string
	}{{me, "MyCode01"}, {other, "Other001"}} {
		addRequestLink(t, db, m.id, m.code, "이름")
		addRequestRow(t, db, m.id, song, "민수", "k", 0)
		_, err := db.Exec(`insert into song_request_block values ($1, 'x')`, m.id)
		require.NoError(t, err)
	}
	code, _ := callKeep(t, Withdraw(db, rdb), me, "POST", "/", `{"refreshToken":"x"}`)
	require.Equal(t, http.StatusOK, code)
	for _, table := range []string{"song_request_link", "song_request", "song_request_block"} {
		assert.Zero(t, countRows(t, db, table+" where member_id = $1", me), table)
		assert.Equal(t, 1, countRows(t, db, table+" where member_id = $1", other), table)
	}
}

// callPath runs h with path params, as memberID.
func callPath(t *testing.T, h gin.HandlerFunc, memberID int64, params gin.Params) (int, string) {
	t.Helper()
	c, rec := pkg.NewTestGinContext("POST", "/", "")
	c.Set("memberId", memberID)
	c.Params = params
	h(c)
	return rec.Code, rec.Body.String()
}

func reqID(id int64) gin.Params     { return gin.Params{{Key: "requestId", Value: fmt.Sprint(id)}} }
func songParam(id int64) gin.Params { return gin.Params{{Key: "songId", Value: fmt.Sprint(id)}} }

// requestList: "곡: 별명 별명" 줄들.
func requestList(t *testing.T, db *sql.DB, memberID int64) []string {
	t.Helper()
	code, body := callPath(t, SongRequestList(db), memberID, nil)
	require.Equal(t, http.StatusOK, code, body)
	require.NotContains(t, strings.ToLower(body), "sender")
	var out struct {
		Data struct {
			Songs []struct {
				SongName string
				Requests []struct{ Nickname string }
			}
		}
	}
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	lines := []string{}
	for _, s := range out.Data.Songs {
		line := s.SongName + ":"
		for _, r := range s.Requests {
			line += " " + r.Nickname
		}
		lines = append(lines, line)
	}
	return lines
}

func TestSongRequestList(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := insMember(t, db, "m@t.com", "KAKAO", "선우")
	guest := insMember(t, db, "g@t.com", "Anonymous", "Anonymous")
	for _, id := range []int64{me, guest} {
		code, body := callPath(t, SongRequestList(db), id, nil)
		assert.Equal(t, http.StatusOK, code)
		assert.JSONEq(t, `{"message":"success","data":{"link":null,"songs":[]}}`, body)
	}

	addRequestLink(t, db, me, "MyCode01", "선우")
	a, b, c := addNamedSong(t, db, "A", "가수", 11, 0), addNamedSong(t, db, "B", "가수", 12, 0), addNamedSong(t, db, "C", "가수", 13, 0)
	addRequestRow(t, db, me, a, "민수", "s1", 5)
	addRequestRow(t, db, me, a, "지은", "s2", 4)
	addRequestRow(t, db, me, b, "민수", "s1", 3)
	last := addRequestRow(t, db, me, b, "익명", "s3", 2)
	addRequestRow(t, db, me, c, "민수", "s1", 1)
	addRequestRow(t, db, me, c, "옛날", "s4", 31)
	done := addRequestRow(t, db, me, c, "끝남", "s5", 0)
	_, err := db.Exec(`update song_request set done_at = now() where song_request_id = $1`, done)
	require.NoError(t, err)

	assert.Equal(t, []string{"B: 익명 민수", "A: 지은 민수", "C: 민수"}, requestList(t, db, me))
	code, d := callKeep(t, SongRequestList(db), me, "GET", "/", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, map[string]any{"url": songRequestBase + "MyCode01", "displayName": "선우", "isOpen": true}, d["link"])
	first := d["songs"].([]any)[0].(map[string]any)
	assert.Equal(t, float64(b), first["songId"])
	assert.Equal(t, float64(12), first["songNumber"])
	assert.Equal(t, "가수", first["singerName"])
	assert.Equal(t, "", first["album"])
	r := first["requests"].([]any)[0].(map[string]any)
	assert.Equal(t, float64(last), r["requestId"])
	assert.NotEmpty(t, r["createdAt"])
}

func TestSongRequestDone(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := insMember(t, db, "m@t.com", "KAKAO", "선우")
	addRequestLink(t, db, me, "MyCode01", "선우")
	a, b := addNamedSong(t, db, "A", "가수", 1, 0), addNamedSong(t, db, "B", "가수", 2, 0)
	addRequestRow(t, db, me, a, "민수", "s1", 1)
	addRequestRow(t, db, me, a, "지은", "s2", 1)
	addRequestRow(t, db, me, b, "민수", "s1", 1)
	for i := 0; i < 2; i++ {
		code, body := callPath(t, SongRequestDone(db), me, songParam(a))
		require.Equal(t, http.StatusOK, code, body)
		assert.Equal(t, []string{"B: 민수"}, requestList(t, db, me))
	}
	addRequestRow(t, db, me, a, "민수", "s1", 0) // 뺀 뒤에는 같은 사람이 같은 곡을 다시 보낼 수 있다
	assert.Equal(t, []string{"A: 민수", "B: 민수"}, requestList(t, db, me))
}

func TestSongRequestReport(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := insMember(t, db, "m@t.com", "KAKAO", "선우")
	addRequestLink(t, db, me, "MyCode01", "선우")
	a, b := addNamedSong(t, db, "A", "가수", 1, 0), addNamedSong(t, db, "B", "가수", 2, 0)
	bad := addRequestRow(t, db, me, a, "민수", "s1", 1)
	addRequestRow(t, db, me, a, "지은", "s2", 1)
	addRequestRow(t, db, me, b, "민수", "s1", 1)
	for i := 0; i < 2; i++ {
		code, body := callPath(t, SongRequestReport(db), me, reqID(bad))
		require.Equal(t, http.StatusOK, code, body)
	}
	assert.Equal(t, []string{"A: 지은"}, requestList(t, db, me))
	assert.Equal(t, 1, countRows(t, db, "song_request where reported_at is not null"))
	assert.Equal(t, 1, countRows(t, db, "song_request where reported_at is not null and song_request_id = $1", bad))
	assert.Equal(t, 1, countRows(t, db, "song_request_block where member_id = $1 and sender_key = 's1'", me))
}

func TestSongRequestUnblock(t *testing.T) {
	db := pkg.NewTestPG(t)
	me, other := insMember(t, db, "m@t.com", "KAKAO", "선우"), insMember(t, db, "o@t.com", "KAKAO", "지은")
	addRequestLink(t, db, me, "MyCode01", "선우")
	addRequestLink(t, db, other, "Other001", "지은")
	_, err := db.Exec(`insert into song_request_block values ($1, 'a'), ($1, 'b'), ($2, 'a')`, me, other)
	require.NoError(t, err)
	code, body := callPath(t, SongRequestUnblock(db), me, nil)
	require.Equal(t, http.StatusOK, code, body)
	assert.Zero(t, countRows(t, db, "song_request_block where member_id = $1", me))
	assert.Equal(t, 1, countRows(t, db, "song_request_block"))
}

func TestSongRequestOtherMember(t *testing.T) {
	db := pkg.NewTestPG(t)
	me, other := insMember(t, db, "m@t.com", "KAKAO", "선우"), insMember(t, db, "o@t.com", "KAKAO", "지은")
	addRequestLink(t, db, me, "MyCode01", "선우")
	addRequestLink(t, db, other, "Other001", "지은")
	a := addNamedSong(t, db, "A", "가수", 1, 0)
	theirs := addRequestRow(t, db, other, a, "민수", "s1", 1)

	code, _ := callPath(t, SongRequestReport(db), me, reqID(theirs))
	assert.Equal(t, http.StatusNotFound, code)
	assert.Zero(t, countRows(t, db, "song_request_block"))
	code, _ = callPath(t, SongRequestDone(db), me, songParam(a))
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, []string{"A: 민수"}, requestList(t, db, other))
}

func TestSongRequestBadID(t *testing.T) {
	db := pkg.NewTestPG(t)
	code, _ := callPath(t, SongRequestDone(db), 1, gin.Params{{Key: "songId", Value: "x"}})
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = callPath(t, SongRequestReport(db), 1, gin.Params{{Key: "requestId", Value: "x"}})
	assert.Equal(t, http.StatusBadRequest, code)
}

func TestSongRequestClear(t *testing.T) {
	db := pkg.NewTestPG(t)
	me, other := insMember(t, db, "m@t.com", "KAKAO", "선우"), insMember(t, db, "o@t.com", "KAKAO", "지은")
	addRequestLink(t, db, me, "MyCode01", "선우")
	addRequestLink(t, db, other, "Other001", "지은")
	a, b := addNamedSong(t, db, "A", "가수", 1, 0), addNamedSong(t, db, "B", "가수", 2, 0)
	addRequestRow(t, db, me, a, "민수", "s1", 1)
	addRequestRow(t, db, me, b, "지은", "s2", 1)
	addRequestRow(t, db, other, a, "민수", "s1", 1)
	code, body := callPath(t, SongRequestClear(db), me, nil)
	require.Equal(t, http.StatusOK, code, body)
	assert.Empty(t, requestList(t, db, me))
	assert.Equal(t, []string{"A: 민수"}, requestList(t, db, other))
}

package handler

import (
	"database/sql"
	"net/http"
	"regexp"
	"testing"

	"SingSong-Server/internal/pkg"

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
		{"a‮b\n", "ab", true},
		{"👨‍👩‍👧", "👨‍👩‍👧", true},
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

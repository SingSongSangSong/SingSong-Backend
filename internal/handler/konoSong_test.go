package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func locationConsent(t *testing.T, db *sql.DB, member int64, agreed bool) int {
	t.Helper()
	code, _ := callKeep(t, PutLocationConsent(db), member, "PUT", "/", fmt.Sprintf(`{"agreed":%t}`, agreed))
	return code
}

func floatSong(t *testing.T, db *sql.DB, member, kono, song int64, on bool) int {
	t.Helper()
	code, _ := callKeep(t, PutKonoSong(db), member, "PUT", "/", fmt.Sprintf(`{"konoId":%d,"songId":%d,"on":%t}`, kono, song, on))
	return code
}

func konoSongs(t *testing.T, db *sql.DB, member int64, query string) KonoSongsResponse {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/konos/songs?"+query, "")
	c.Set("memberId", member)
	KonoSongs(db)(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out struct{ Data KonoSongsResponse }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.NotNil(t, out.Data.Konos, "konos must be [] not null")
	return out.Data
}

func ageKonoSongs(t *testing.T, db *sql.DB, ago string) {
	t.Helper()
	_, err := db.Exec(`update kono_song set created_at = now() - $1::interval`, ago)
	require.NoError(t, err)
}

func TestFloatNeedsConsentMemberAndOpenKono(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, guest, s := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "Anonymous"), addTestSong(t, db, 1)
	k, closed := addKono(t, db, "a", 37.5, 127.5, true, false), addKono(t, db, "closed", 37.5, 127.5, false, false)

	assert.Equal(t, http.StatusForbidden, floatSong(t, db, m, k, s, true), "no consent yet")
	assert.Equal(t, http.StatusForbidden, locationConsent(t, db, guest, true))
	assert.Equal(t, http.StatusForbidden, floatSong(t, db, guest, k, s, true))
	assert.Equal(t, 0, countRows(t, db, "kono_song where $1 = 1", 1))
	assert.Equal(t, 0, countRows(t, db, "location_log where $1 = 1", 1))

	require.Equal(t, http.StatusOK, locationConsent(t, db, m, true))
	assert.Equal(t, http.StatusNotFound, floatSong(t, db, m, closed, s, true))
	assert.Equal(t, http.StatusNotFound, floatSong(t, db, m, k, 999999, true))
	require.Equal(t, http.StatusOK, floatSong(t, db, m, k, s, true))
	require.Equal(t, http.StatusOK, floatSong(t, db, m, k, s, true), "again keeps one row")
	assert.Equal(t, 1, countRows(t, db, "kono_song where member_id = $1", m))
	assert.Equal(t, 2, countRows(t, db, "location_log where member_id = $1", m), "every use is recorded")

	require.Equal(t, http.StatusOK, floatSong(t, db, m, k, s, false))
	assert.Equal(t, 0, countRows(t, db, "kono_song where member_id = $1", m))
}

func TestKonoSongsList(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, other := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	s1, s2 := addTestSong(t, db, 1), addTestSong(t, db, 2)
	k, far := addKono(t, db, "a", 37.5, 127.5, true, true), addKono(t, db, "far", 35.1, 129, true, false)
	farther := addKono(t, db, "farther", 33.2, 126.5, true, false)

	out := konoSongs(t, db, m, box)
	assert.Empty(t, out.Konos)
	assert.Nil(t, out.Nearest, "nothing floats anywhere")

	for _, id := range []int64{m, other} {
		require.Equal(t, http.StatusOK, locationConsent(t, db, id, true))
	}
	require.Equal(t, http.StatusOK, floatSong(t, db, other, far, s1, true))
	require.Equal(t, http.StatusOK, floatSong(t, db, other, farther, s1, true))
	out = konoSongs(t, db, m, box)
	assert.Empty(t, out.Konos)
	require.NotNil(t, out.Nearest)
	assert.Equal(t, 35.1, out.Nearest.Lat)

	// 같은 곡을 둘이 띄우면 한 줄, 내 것이면 mine
	floatSong(t, db, m, k, s1, true)
	floatSong(t, db, other, k, s1, true)
	floatSong(t, db, other, k, s2, true)
	out = konoSongs(t, db, m, box)
	assert.Nil(t, out.Nearest)
	require.Len(t, out.Konos, 1)
	assert.Equal(t, k, out.Konos[0].KonoID)
	assert.Equal(t, true, *out.Konos[0].Coin)
	require.Len(t, out.Konos[0].Songs, 2)
	assert.Equal(t, s1, out.Konos[0].Songs[0].SongID, "mine first")
	assert.True(t, out.Konos[0].Songs[0].Mine)
	assert.False(t, out.Konos[0].Songs[1].Mine)

	ageKonoSongs(t, db, "6 days 23 hours")
	assert.Len(t, konoSongs(t, db, m, box).Konos, 1)
	ageKonoSongs(t, db, "7 days 1 minute")
	out = konoSongs(t, db, m, box)
	assert.Empty(t, out.Konos)
	assert.Nil(t, out.Nearest)
}

func TestKonoSongsBadBox(t *testing.T) {
	db := pkg.NewTestPG(t)
	c, rec := pkg.NewTestGinContext("GET", "/konos/songs?minLat=x", "")
	c.Set("memberId", int64(1))
	KonoSongs(db)(c)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestPickTellsEveryOwnerOnce(t *testing.T) {
	db := pkg.NewTestPG(t)
	a, b, picker := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	s := addTestSong(t, db, 1)
	k := addKono(t, db, "비밀코노", 37.5, 127.5, true, false)
	for _, id := range []int64{a, b} {
		locationConsent(t, db, id, true)
		require.Equal(t, http.StatusOK, floatSong(t, db, id, k, s, true))
	}
	body := fmt.Sprintf(`{"konoId":%d,"songId":%d}`, k, s)
	pick := func(member int64) {
		code, _ := callKeep(t, PickKonoSong(db, nil), member, "POST", "/", body)
		require.Equal(t, http.StatusOK, code)
	}
	told := func(member int64) int {
		return countRows(t, db, "notification_history where member_id = $1", member)
	}

	pick(picker)
	pick(picker)
	require.Eventually(t, func() bool { return told(a) == 1 && told(b) == 1 }, 3*time.Second, 20*time.Millisecond)
	pick(a) // a도 띄운 사람: 자기에게는 안 가고 b에게만
	require.Eventually(t, func() bool { return told(b) == 2 }, 3*time.Second, 20*time.Millisecond)
	assert.Equal(t, 1, told(a))
	assert.Equal(t, 0, told(picker))
	assert.Equal(t, 0, countRows(t, db, "notification_history where title || body like '%' || $1 || '%'", "비밀코노"), "the place stays out of the push")

	// 다른 코노에 또 띄우거나 내렸다 다시 띄워도 같은 사람이 두 번 알리지 않는다
	k2 := addKono(t, db, "둘째", 37.5, 127.5, true, false)
	floatSong(t, db, a, k2, s, true)
	callKeep(t, PickKonoSong(db, nil), picker, "POST", "/", fmt.Sprintf(`{"konoId":%d,"songId":%d}`, k2, s))
	floatSong(t, db, a, k, s, false)
	floatSong(t, db, a, k, s, true)
	pick(picker)
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 1, told(a))

	// 7일이 지나면 지우기 전이라도 알리지 않는다
	ageKonoSongs(t, db, "8 days")
	pick(addProviderMember(t, db, "kakao"))
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 1, told(a))
}

func TestKonoSongsGoAway(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m, stays := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	s := addTestSong(t, db, 1)
	k := addKono(t, db, "a", 37.5, 127.5, true, false)
	mine := func() int { return countRows(t, db, "kono_song where member_id = $1", m) }
	float := func() {
		t.Helper()
		require.Equal(t, http.StatusOK, locationConsent(t, db, m, true))
		require.Equal(t, http.StatusOK, floatSong(t, db, m, k, s, true))
		require.Equal(t, 1, mine())
	}
	locationConsent(t, db, stays, true)
	floatSong(t, db, stays, k, s, true)

	float() // 동의 철회
	require.Equal(t, http.StatusOK, locationConsent(t, db, m, false))
	assert.Equal(t, 0, mine())
	assert.Equal(t, http.StatusForbidden, floatSong(t, db, m, k, s, true), "a late request after withdrawing")
	_, data := callKeep(t, GetLocationConsent(db), m, "GET", "/", "")
	assert.Equal(t, false, data["agreed"])

	float() // 불렀어요 취소
	callSong(t, UnsingSong(db), m, "DELETE", s)
	assert.Equal(t, 0, mine())

	float() // 지난번에 띄운 곡은 오늘 취소해도 그대로
	ageKonoSongs(t, db, "1 day")
	callSong(t, UnsingSong(db), m, "DELETE", s)
	assert.Equal(t, 1, mine())

	float() // 탈퇴
	_, err := db.Exec(`insert into kono_song_pick (owner_id, song_info_id, picker_id) values ($1, $3, $2), ($2, $3, $1)`, m, stays, s)
	require.NoError(t, err)
	code, _ := callKeep(t, Withdraw(db, rdb, nil), m, "POST", "/", `{"refreshToken":"x"}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, 0, mine())
	assert.Equal(t, 0, countRows(t, db, "member_location_consent where member_id = $1", m))
	assert.Equal(t, 0, countRows(t, db, "kono_song_pick where $1 in (owner_id, picker_id)", m))
	assert.Equal(t, http.StatusForbidden, locationConsent(t, db, m, true), "a token that outlives the member")
	assert.Equal(t, http.StatusForbidden, floatSong(t, db, m, k, s, true))
	assert.Equal(t, 1, countRows(t, db, "kono_song where member_id = $1", stays))
}

func TestPurgeKonoSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, s := addProviderMember(t, db, "kakao"), addTestSong(t, db, 1)
	k, k2 := addKono(t, db, "a", 37.5, 127.5, true, false), addKono(t, db, "b", 37.5, 127.5, true, false)
	locationConsent(t, db, m, true)
	floatSong(t, db, m, k, s, true)
	ageKonoSongs(t, db, "8 days")
	_, err := db.Exec(`update location_log set created_at = now() - interval '7 months'`)
	require.NoError(t, err)
	floatSong(t, db, m, k2, s, true)
	picker := addProviderMember(t, db, "kakao")
	_, err = db.Exec(`insert into kono_song_pick values ($1, $3, $2, now() - interval '31 days'), ($2, $3, $1, now() - interval '29 days')`, m, picker, s)
	require.NoError(t, err)

	require.NoError(t, PurgeKonoSongs(t.Context(), db))
	assert.Equal(t, 0, countRows(t, db, "kono_song where kono_id = $1", k))
	assert.Equal(t, 1, countRows(t, db, "kono_song where kono_id = $1", k2))
	assert.Equal(t, 1, countRows(t, db, "location_log where member_id = $1", m))
	assert.Equal(t, 0, countRows(t, db, "kono_song_pick where owner_id = $1", m))
	assert.Equal(t, 1, countRows(t, db, "kono_song_pick where owner_id = $1", picker))
}

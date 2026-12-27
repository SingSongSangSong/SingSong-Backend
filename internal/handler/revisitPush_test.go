package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	firebase "firebase.google.com/go/v4"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"
)

// pushNoon: 낮 시간 고정 now(밤에는 RunNewSongPush가 막힌다).
var pushNoon = time.Date(2026, 12, 24, 12, 30, 0, 0, konoKST)

type sentPush struct {
	tokens      []string
	title, body string
	data        map[string]string
}

func fakeSend(calls *[]sentPush, failed int, err error) PushSend {
	return func(_ context.Context, tokens []string, title, body string, data map[string]string) (int, error) {
		*calls = append(*calls, sentPush{tokens, title, body, data})
		return failed, err
	}
}

// addSong: insertedAt nil = 크롤러 열 이전 행.
func addSong(t *testing.T, db *sql.DB, name, artist string, number int, insertedAt any, createdAt time.Time, mr bool) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, song_number, inserted_at, created_at, is_mr) values ($1,$2,$3,$4,$5,$6) returning song_info_id`,
		name, artist, number, insertedAt, createdAt, mr).Scan(&id))
	return id
}

func addConsent(t *testing.T, db *sql.DB, member int64, agreed bool) {
	t.Helper()
	_, err := db.Exec(`insert into member_marketing_consent (member_id, agreed, agreed_at) values ($1, $2, now())`, member, agreed)
	require.NoError(t, err)
}

func addToken(t *testing.T, db *sql.DB, member int64, active, deleted bool) string {
	t.Helper()
	var tok string
	require.NoError(t, db.QueryRow(`insert into member_device_token (member_id, device_token, is_activate, deleted_at)
		values ($1, gen_random_uuid()::text, $2, case when $3 then now() end) returning device_token`, member, active, deleted).Scan(&tok))
	return tok
}

// addPushMember: 동의 + 켜진 토큰 하나인 회원.
func addPushMember(t *testing.T, db *sql.DB) (int64, string) {
	t.Helper()
	m := addProviderMember(t, db, "Kakao")
	addConsent(t, db, m, true)
	return m, addToken(t, db, m, true, false)
}

func addKeep(t *testing.T, db *sql.DB, member, song int64) {
	t.Helper()
	var list int64
	require.NoError(t, db.QueryRow(`insert into keep_list (member_id, keep_name) values ($1, 'k') returning keep_list_id`, member).Scan(&list))
	_, err := db.Exec(`insert into keep_song (keep_list_id, song_info_id, song_number) values ($1, $2, 1)`, list, song)
	require.NoError(t, err)
}

func pushRows(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from notification_history where kind is not null`).Scan(&n))
	return n
}

func TestPushTargetsExcludes(t *testing.T) {
	db := pkg.NewTestPG(t)
	ok, tok := addPushMember(t, db)

	refused := addProviderMember(t, db, "Kakao")
	addConsent(t, db, refused, false)
	addToken(t, db, refused, true, false)

	noRow := addProviderMember(t, db, "Kakao")
	addToken(t, db, noRow, true, false)

	gone, _ := addPushMember(t, db)
	_, err := db.Exec(`update member set deleted_at = now() where member_id = $1`, gone)
	require.NoError(t, err)

	sample := addProviderMember(t, db, "SAMPLE")
	addConsent(t, db, sample, true)
	addToken(t, db, sample, true, false)

	noToken := addProviderMember(t, db, "Kakao")
	addConsent(t, db, noToken, true)

	off := addProviderMember(t, db, "Kakao")
	addConsent(t, db, off, true)
	addToken(t, db, off, false, false)
	addToken(t, db, off, true, true)

	targets, err := pushTargets(context.Background(), db, PushNewSong)
	require.NoError(t, err)
	require.Len(t, targets, 1)
	assert.Equal(t, ok, targets[0].MemberID)
	assert.Equal(t, []string{tok}, targets[0].Tokens)
}

// 끈 종류만 빠지고 나머지는 계속 받는다.
func TestPushTargetsSkipMutedKind(t *testing.T) {
	db := pkg.NewTestPG(t)
	noSong, noChart := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	for id, column := range map[int64]string{noSong: "new_song", noChart: "peer_chart"} {
		addConsent(t, db, id, true)
		addToken(t, db, id, true, false)
		_, err := db.Exec(`update member_marketing_consent set `+column+` = false where member_id = $1`, id)
		require.NoError(t, err)
	}
	for kind, want := range map[string]int64{PushNewSong: noChart, PushPeerChart: noSong} {
		targets, err := pushTargets(context.Background(), db, kind)
		require.NoError(t, err)
		require.Len(t, targets, 1, kind)
		assert.Equal(t, want, targets[0].MemberID, kind)
	}
	_, err := pushTargets(context.Background(), db, "OTHER")
	assert.Error(t, err)
}

func TestPushTargetsSkipSharedToken(t *testing.T) {
	db := pkg.NewTestPG(t)
	a, shared := addPushMember(t, db)
	own := addToken(t, db, a, true, false)
	b := addProviderMember(t, db, "Kakao")
	addConsent(t, db, b, true)
	_, err := db.Exec(`insert into member_device_token (member_id, device_token) values ($1, $2)`, b, shared)
	require.NoError(t, err)

	targets, err := pushTargets(context.Background(), db, PushNewSong)
	require.NoError(t, err)
	require.Len(t, targets, 1)
	assert.Equal(t, a, targets[0].MemberID)
	assert.Equal(t, []string{own}, targets[0].Tokens)
}

func TestPushHourAllowed(t *testing.T) {
	for utc, want := range map[string]bool{
		"2026-12-23T22:59:00Z": false, // 07:59 KST
		"2026-12-23T23:00:00Z": true,  // 08:00
		"2026-12-24T11:59:00Z": true,  // 20:59
		"2026-12-24T12:00:00Z": false, // 21:00
	} {
		v, err := time.Parse(time.RFC3339, utc)
		require.NoError(t, err)
		assert.Equal(t, want, pushHourAllowed(v), utc)
	}
}

func TestRunNewSongPushRefusesNight(t *testing.T) {
	db := pkg.NewTestPG(t)
	night := time.Date(2026, 12, 24, 22, 0, 0, 0, konoKST)
	newSongFan(t, db, night)
	for _, dry := range []bool{false, true} {
		var calls []sentPush
		_, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), night, dry)
		assert.ErrorContains(t, err, "night")
		assert.Empty(t, calls)
	}
	assert.Equal(t, 0, pushRows(t, db))
}

func TestPushFavoriteArtistKeepOrTwoClicks(t *testing.T) {
	db := pkg.NewTestPG(t)
	now := pushNoon
	old := now.AddDate(-1, 0, 0)
	for _, a := range []string{"담은가수", "두번가수", "한번가수"} {
		addSong(t, db, a+" 신곡", a, len(a), now.Add(-time.Hour), now.AddDate(0, 0, -1), false)
	}

	kept, keptTok := addPushMember(t, db)
	addKeep(t, db, kept, addSong(t, db, "옛곡1", "담은가수", 1, nil, old, false))

	twice, twiceTok := addPushMember(t, db)
	s2 := addSong(t, db, "옛곡2", "두번가수", 2, nil, old, false)
	act(t, db, twice, s2, "CLICK", 1, "1 day")
	act(t, db, twice, s2, "CLICK", 1, "2 days")

	once, _ := addPushMember(t, db)
	act(t, db, once, addSong(t, db, "옛곡3", "한번가수", 3, nil, old, false), "CLICK", 1, "1 day")

	var calls []sentPush
	st, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	got := map[string]string{}
	for _, c := range calls {
		got[c.tokens[0]] = c.title
	}
	assert.Equal(t, map[string]string{
		keptTok:  "(광고) 담은가수 신곡, 이제 TJ에서 불러요",
		twiceTok: "(광고) 두번가수 신곡, 이제 TJ에서 불러요",
	}, got)
	assert.Equal(t, 3, st.Targets)
	assert.Equal(t, 2, st.Sent)
	assert.Equal(t, 1, st.Skipped["no_song"])
}

func TestRunNewSongPushCopy(t *testing.T) {
	t.Run("one song", func(t *testing.T) {
		db := pkg.NewTestPG(t)
		now := pushNoon
		m, _ := addPushMember(t, db)
		addKeep(t, db, m, addSong(t, db, "I AM", "아이브", 1, nil, now.AddDate(-1, 0, 0), false))
		song := addSong(t, db, "REBEL HEART", "아이브", 12345, now.Add(-time.Hour), now.AddDate(0, 0, -1), false)

		var calls []sentPush
		_, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
		require.NoError(t, err)
		require.Len(t, calls, 1)
		assert.Equal(t, "(광고) 아이브 신곡, 이제 TJ에서 불러요", calls[0].title)
		assert.Equal(t, "'REBEL HEART' TJ 12345번 · 수신거부: 설정 > 노래 알림", calls[0].body)
		link, err := CreateSongDeepLink(db, song)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"screenType": "SONG", "screenId": strconv.FormatInt(song, 10), "deepLink": link, "kind": "NEW_SONG"}, calls[0].data)
	})
	t.Run("two songs", func(t *testing.T) {
		db := pkg.NewTestPG(t)
		now := pushNoon
		m, _ := addPushMember(t, db)
		addKeep(t, db, m, addSong(t, db, "I AM", "아이브", 1, nil, now.AddDate(-1, 0, 0), false))
		addSong(t, db, "OLDER", "아이브", 11111, now.Add(-time.Hour), now.AddDate(0, 0, -3), false)
		first := addSong(t, db, "REBEL HEART", "아이브", 12345, now.Add(-time.Hour), now.AddDate(0, 0, -1), false)

		var calls []sentPush
		_, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
		require.NoError(t, err)
		require.Len(t, calls, 1)
		assert.Equal(t, "(광고) 아이브 신곡 외 1곡이 TJ에 나왔어요", calls[0].title)
		assert.Equal(t, "'REBEL HEART' TJ 12345번 · 수신거부: 설정 > 노래 알림", calls[0].body)
		assert.Equal(t, strconv.FormatInt(first, 10), calls[0].data["screenId"])
	})
}

// The member's last used phone decides the language; the ad mark and the way to opt out stay.
func TestRevisitPushLang(t *testing.T) {
	now := pushNoon
	t.Run("new song", func(t *testing.T) {
		db := pkg.NewTestPG(t)
		m, _ := addPushMember(t, db)
		_, err := db.Exec(`update member_device_token set updated_at = now() - interval '1 day' where member_id = $1`, m)
		require.NoError(t, err)
		ActivateDeviceToken(db, "phone", m, "en")
		addKeep(t, db, m, addSong(t, db, "봄날", "방탄소년단", 1, nil, now.AddDate(-1, 0, 0), false))
		song := addSong(t, db, "여름날", "방탄소년단", 12345, now.Add(-time.Hour), now.AddDate(0, 0, -1), false)
		_, err = db.Exec(`insert into song_foreign_name (song_info_id, name_roman, artist_en) values ($1, 'yeoreumnal', 'BTS')`, song)
		require.NoError(t, err)

		var calls []sentPush
		_, err = RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
		require.NoError(t, err)
		require.Len(t, calls, 1)
		assert.Equal(t, "(광고) New BTS song on TJ", calls[0].title)
		assert.Equal(t, "'yeoreumnal' TJ 12345 · Opt out: Settings > Song reminders", calls[0].body)
	})
	t.Run("chart", func(t *testing.T) {
		db, rdb, m, _ := peerFixture(t, peerEvening)
		_, err := db.Exec(`update member_device_token set lang = 'en' where member_id = $1`, m)
		require.NoError(t, err)
		var calls []sentPush
		_, err = RunPeerChartPush(context.Background(), db, rdb, fakeSend(&calls, 0, nil), peerEvening, false)
		require.NoError(t, err)
		require.Len(t, calls, 1)
		assert.Equal(t, "(광고) SingSong chart for your age: #1", calls[0].title)
		assert.Contains(t, calls[0].body, "'곡1'", "a song without a foreign name keeps its own")
		assert.Contains(t, calls[0].body, "Opt out: Settings > Song reminders")
	})
}

func TestRunNewSongPushIgnoresOldAndBackfill(t *testing.T) {
	db := pkg.NewTestPG(t)
	now := pushNoon
	m, _ := addPushMember(t, db)
	addKeep(t, db, m, addSong(t, db, "I AM", "아이브", 1, nil, now.AddDate(-1, 0, 0), false))
	addSong(t, db, "열 이전", "아이브", 2, nil, now.AddDate(0, 0, -1), false)
	addSong(t, db, "백필", "아이브", 3, now.Add(-time.Hour), now.AddDate(0, 0, -10), false)
	addSong(t, db, "어제 넣음", "아이브", 4, now.Add(-37*time.Hour), now.AddDate(0, 0, -2), false)

	var calls []sentPush
	st, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	assert.Empty(t, calls)
	assert.Equal(t, 1, st.Skipped["no_song"])

	addSong(t, db, "REBEL HEART", "아이브", 12346, now.Add(-time.Hour), now.AddDate(0, 0, -1), true)
	addSong(t, db, "REBEL HEART", "아이브", 12345, now.Add(-time.Hour), now.AddDate(0, 0, -1), false)
	addSong(t, db, "REBEL HEART", "아이브", 12347, now.Add(-time.Hour), now.AddDate(0, 0, -1), false) // 같은 곡 다른 번호
	_, err = RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, "(광고) 아이브 신곡, 이제 TJ에서 불러요", calls[0].title)
	assert.Equal(t, "'REBEL HEART' TJ 12345번 · 수신거부: 설정 > 노래 알림", calls[0].body)
}

// TJ에 먼저 올라온 발매 전 곡(created_at이 미래)은 아직 신곡으로 알리지 않는다.
func TestRunNewSongPushSkipsUnreleased(t *testing.T) {
	db := pkg.NewTestPG(t)
	now := pushNoon
	m, _ := addPushMember(t, db)
	addKeep(t, db, m, addSong(t, db, "I AM", "아이브", 1, nil, now.AddDate(-1, 0, 0), false))
	addSong(t, db, "발매 전", "아이브", 2, now.Add(-time.Hour), now.AddDate(0, 0, 3), false)

	var calls []sentPush
	st, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	assert.Empty(t, calls)
	assert.Equal(t, 1, st.Skipped["no_song"])
}

// 일요일에 받은 곡은 주가 바뀐 월요일에도(아직 36시간 안) 다시 보내지 않는다.
func TestRunNewSongPushNoRepeatAcrossWeek(t *testing.T) {
	db := pkg.NewTestPG(t)
	sunday := time.Date(2026, 12, 27, 12, 30, 0, 0, konoKST)
	monday := sunday.AddDate(0, 0, 1)
	m, _ := addPushMember(t, db)
	addKeep(t, db, m, addSong(t, db, "I AM", "아이브", 1, nil, sunday.AddDate(-1, 0, 0), false))
	addSong(t, db, "REBEL HEART", "아이브", 12345, time.Date(2026, 12, 27, 6, 10, 0, 0, konoKST), sunday.AddDate(0, 0, -1), false)

	var calls []sentPush
	_, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), sunday, false)
	require.NoError(t, err)
	require.Len(t, calls, 1)

	st, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), monday, false)
	require.NoError(t, err)
	assert.Len(t, calls, 1)
	assert.Equal(t, 1, st.Skipped["no_song"])

	// 월요일에 새로 들어온 다른 곡만 보낸다.
	other := addSong(t, db, "ATTITUDE", "아이브", 12346, monday.Add(-time.Hour), monday.AddDate(0, 0, -1), false)
	_, err = RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), monday, false)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	assert.Equal(t, strconv.FormatInt(other, 10), calls[1].data["screenId"])
	assert.Equal(t, "(광고) 아이브 신곡, 이제 TJ에서 불러요", calls[1].title)
}

// newSongFan: 아이브를 담은 동의 회원 + 아이브 새 곡 하나.
func newSongFan(t *testing.T, db *sql.DB, now time.Time) int64 {
	t.Helper()
	m, _ := addPushMember(t, db)
	addKeep(t, db, m, addSong(t, db, "I AM", "아이브", 1, nil, now.AddDate(-1, 0, 0), false))
	addSong(t, db, "REBEL HEART", "아이브", 12345, now.Add(-time.Hour), now.AddDate(0, 0, -1), false)
	return m
}

func TestClaimPushCountsMemberNotDevice(t *testing.T) {
	db := pkg.NewTestPG(t)
	now := pushNoon
	m := newSongFan(t, db, now)
	addToken(t, db, m, true, false)

	var calls []sentPush
	st, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Len(t, calls[0].tokens, 2)
	assert.Equal(t, 1, pushRows(t, db))
	assert.Equal(t, 1, st.Sent)
}

func TestRunNewSongPushTwiceSameDay(t *testing.T) {
	db := pkg.NewTestPG(t)
	now := pushNoon
	newSongFan(t, db, now)

	var calls []sentPush
	_, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	// 같은 날 들어온 다른 곡도 하루 1번에 막힌다(받은 곡은 아예 다시 안 고른다).
	addSong(t, db, "ATTITUDE", "아이브", 12346, now.Add(-time.Minute), now.AddDate(0, 0, -1), false)
	st, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	assert.Len(t, calls, 1)
	assert.Equal(t, 0, st.Sent)
	assert.Equal(t, 1, st.Skipped["already_today"])
	assert.Equal(t, "targets=1 sent=0 failed=0 skipped=already_today:1", st.String())
}

func TestClaimPushWeekCap(t *testing.T) {
	db := pkg.NewTestPG(t)
	ctx := context.Background()
	song := addSong(t, db, "s", "a", 1, nil, time.Now(), false)
	addRow := func(m int64, kind, day string) {
		_, err := db.Exec(`insert into notification_history (member_id, title, body, kind, sent_on) values ($1,'t','b',$2,$3)`, m, kind, day)
		require.NoError(t, err)
	}
	// 2026-12-21(월)~27(일) KST 주. UTC로 넘겨 KST 변환까지 본다.
	at := func(s string) time.Time { v, err := time.Parse(time.RFC3339, s); require.NoError(t, err); return v }
	claim := func(m int64, kind, now string) (bool, string) {
		ok, reason, err := claimPush(ctx, db, m, kind, at(now), "t", "b", song)
		require.NoError(t, err)
		return ok, reason
	}

	full := addProviderMember(t, db, "Kakao")
	addRow(full, PushPeerChart, "2026-12-21")
	addRow(full, PushPeerChart, "2026-12-22")
	ok, reason := claim(full, PushNewSong, "2026-12-27T14:59:00Z") // 일 23:59 KST
	assert.False(t, ok)
	assert.Equal(t, "week_full", reason)
	ok, _ = claim(full, PushNewSong, "2026-12-27T15:00:00Z") // 다음 주 월 00:00 KST
	assert.True(t, ok)
	var sentOn string
	require.NoError(t, db.QueryRow(`select sent_on::text from notification_history where member_id=$1 and kind=$2`, full, PushNewSong).Scan(&sentOn))
	assert.Equal(t, "2026-12-28", sentOn)

	one := addProviderMember(t, db, "Kakao")
	addRow(one, PushNewSong, "2026-12-21")
	ok, reason = claim(one, PushNewSong, "2026-12-23T03:30:00Z")
	assert.False(t, ok)
	assert.Equal(t, "week_new_song", reason)
	ok, _ = claim(one, PushPeerChart, "2026-12-24T09:30:00Z")
	assert.True(t, ok)
	ok, reason = claim(one, PushPeerChart, "2026-12-24T10:00:00Z")
	assert.False(t, ok)
	assert.Equal(t, "already_today", reason)
	ok, _ = claim(one, PushNewSong, "2026-12-28T03:30:00Z")
	assert.True(t, ok)
}

func TestRunNewSongPushDryRun(t *testing.T) {
	db := pkg.NewTestPG(t)
	now := pushNoon
	newSongFan(t, db, now)

	var calls []sentPush
	st, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, true)
	require.NoError(t, err)
	assert.Empty(t, calls)
	assert.Equal(t, 0, pushRows(t, db))
	assert.Equal(t, 1, st.Targets)
}

func TestRunNewSongPushSendFails(t *testing.T) {
	t.Run("failed token", func(t *testing.T) {
		db := pkg.NewTestPG(t)
		now := pushNoon
		newSongFan(t, db, now)

		var calls []sentPush
		st, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 1, nil), now, false)
		require.NoError(t, err)
		assert.Equal(t, 1, st.Failed)
		assert.Equal(t, 0, st.Sent)
		assert.Equal(t, 1, pushRows(t, db))

		// 보내다 실패한 곡도 받은 곡으로 쳐 다시 보내지 않는다(claim이 먼저).
		st, err = RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
		require.NoError(t, err)
		assert.Len(t, calls, 1)
		assert.Equal(t, 1, st.Skipped["no_song"])
	})
	t.Run("send error keeps going", func(t *testing.T) {
		db := pkg.NewTestPG(t)
		now := pushNoon
		newSongFan(t, db, now)
		b, _ := addPushMember(t, db)
		addToken(t, db, b, true, false)
		addKeep(t, db, b, addSong(t, db, "LOVE DIVE", "아이브", 2, nil, now.AddDate(-1, 0, 0), false))
		var calls []sentPush
		st, err := RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, errors.New("fcm down")), now, false)
		require.NoError(t, err)
		assert.Len(t, calls, 2)
		assert.Equal(t, 3, st.Failed)
		assert.Equal(t, 2, pushRows(t, db))
	})
}

// setChart: 차트 작업이 쓰는 함수 그대로 써서 형식이 어긋나지 않게 한다.
func setChart(t *testing.T, rdb *redis.Client, now time.Time, gender, age string, songs ...int64) {
	t.Helper()
	items := make([]SongStruct, len(songs))
	for i, id := range songs {
		items[i] = SongStruct{Ranking: i + 1, SongInfoID: int(id), SongName: "곡" + strconv.Itoa(i+1)}
	}
	base, err := chartKeyBase(now)
	require.NoError(t, err)
	require.NoError(t, saveToRedis(context.Background(), rdb, base, map[string]map[string][]SongStruct{gender: {age: items}}))
}

// peerFixture: 20대 남자 회원 + 곡 3개가 든 MALE_20·MIXED_ALL 차트.
func peerFixture(t *testing.T, now time.Time) (*sql.DB, *redis.Client, int64, []int64) {
	t.Helper()
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	m, _ := addPushMember(t, db)
	_, err := db.Exec(`update member set gender = 'MALE', birthyear = 2002 where member_id = $1`, m)
	require.NoError(t, err)
	var songs []int64
	for i := 1; i <= 3; i++ {
		songs = append(songs, addSong(t, db, "곡"+strconv.Itoa(i), "가수", i, nil, now.AddDate(-1, 0, 0), false))
	}
	setChart(t, rdb, now, "MALE", "20", songs...)
	setChart(t, rdb, now, "MIXED", "ALL", songs...)
	return db, rdb, m, songs
}

var peerEvening = time.Date(2026, 12, 24, 18, 30, 0, 0, konoKST)

func TestPeerChartKey(t *testing.T) {
	now := time.Date(2026, 12, 31, 18, 30, 0, 0, konoKST)
	for _, c := range []struct {
		gender     string
		birthyear  int
		key, label string
	}{
		{"MALE", 2002, "MALE_20", "20대 남자"},
		{"FEMALE", 1997, "FEMALE_30", "30대 여자"},
		{"MALE", 1987, "MALE_40+", "40대 이상 남자"},
		{"Unknown", 0, "MIXED_ALL", ""},
		{"Unknown", 2002, "MIXED_ALL", ""},
		{"MALE", 0, "MIXED_ALL", ""},
		{"MALE", 2020, "MIXED_ALL", ""},
	} {
		key, label := peerChartKey(c.gender, c.birthyear, now)
		assert.Equal(t, c.key, key, "%s %d", c.gender, c.birthyear)
		assert.Equal(t, c.label, label, "%s %d", c.gender, c.birthyear)
	}
}

func TestRunPeerChartPushPicksUnkept(t *testing.T) {
	now := peerEvening
	db, rdb, m, songs := peerFixture(t, now)
	addKeep(t, db, m, songs[0])

	var calls []sentPush
	st, err := RunPeerChartPush(context.Background(), db, rdb, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, "(광고) 싱송생송 20대 남자 차트 2위", calls[0].title)
	assert.Equal(t, "'곡2' · 아직 안 담았어요 · 수신거부: 설정 > 노래 알림", calls[0].body)
	link, err := CreateSongDeepLink(db, songs[1])
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"screenType": "SONG", "screenId": strconv.FormatInt(songs[1], 10), "deepLink": link, "kind": "PEER_CHART"}, calls[0].data)
	assert.Equal(t, 1, st.Sent)
	assert.Equal(t, 1, pushRows(t, db))
}

func TestRunPeerChartPushNoRepeat(t *testing.T) {
	now := peerEvening
	db, rdb, m, songs := peerFixture(t, now)
	_, _, err := claimPush(context.Background(), db, m, PushPeerChart, now.AddDate(0, 0, -7), "t", "b", songs[0])
	require.NoError(t, err)

	var calls []sentPush
	_, err = RunPeerChartPush(context.Background(), db, rdb, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, strconv.FormatInt(songs[1], 10), calls[0].data["screenId"])
}

func TestRunPeerChartPushTopTenOnly(t *testing.T) {
	now := peerEvening
	db, rdb, m, songs := peerFixture(t, now)
	addKeep(t, db, m, songs[0])
	ten := []int64{}
	for range 10 {
		ten = append(ten, songs[0])
	}
	setChart(t, rdb, now, "MALE", "20", append(ten, songs[1])...)

	var calls []sentPush
	st, err := RunPeerChartPush(context.Background(), db, rdb, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	assert.Empty(t, calls)
	assert.Equal(t, 1, st.Skipped["no_song"])
}

func TestRunPeerChartPushFallsBackToMixed(t *testing.T) {
	now := peerEvening
	db, rdb, _, _ := peerFixture(t, now)
	base, err := chartKeyBase(now)
	require.NoError(t, err)
	require.NoError(t, rdb.Del(context.Background(), base+"_MALE_20").Err())

	var calls []sentPush
	_, err = RunPeerChartPush(context.Background(), db, rdb, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, "(광고) 싱송생송 노래방 차트 1위", calls[0].title)
}

func TestRunPeerChartPushNoChart(t *testing.T) {
	now := peerEvening
	db, rdb, _, _ := peerFixture(t, now)
	require.NoError(t, rdb.FlushDB(context.Background()).Err())

	var calls []sentPush
	_, err := RunPeerChartPush(context.Background(), db, rdb, fakeSend(&calls, 0, nil), now, false)
	assert.Error(t, err)
	assert.Empty(t, calls)
	assert.Equal(t, 0, pushRows(t, db))
}

func TestRunPeerChartPushWeekCap(t *testing.T) {
	now := peerEvening
	db, rdb, m, _ := peerFixture(t, now)
	for _, day := range []string{"2026-12-21", "2026-12-22"} {
		_, err := db.Exec(`insert into notification_history (member_id, title, body, kind, sent_on) values ($1,'t','b','NEW_SONG',$2)`, m, day)
		require.NoError(t, err)
	}

	var calls []sentPush
	st, err := RunPeerChartPush(context.Background(), db, rdb, fakeSend(&calls, 0, nil), now, false)
	require.NoError(t, err)
	assert.Empty(t, calls)
	assert.Equal(t, 1, st.Skipped["week_full"])
}

func TestRunPeerChartPushDryRunAndNight(t *testing.T) {
	now := peerEvening
	db, rdb, _, _ := peerFixture(t, now)

	var calls []sentPush
	st, err := RunPeerChartPush(context.Background(), db, rdb, fakeSend(&calls, 0, nil), now, true)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Targets)

	night := time.Date(2026, 12, 24, 21, 0, 0, 0, konoKST)
	setChart(t, rdb, night, "MIXED", "ALL", 1)
	for _, dry := range []bool{false, true} {
		_, err := RunPeerChartPush(context.Background(), db, rdb, fakeSend(&calls, 0, nil), night, dry)
		assert.ErrorContains(t, err, "night")
	}
	assert.Empty(t, calls)
	assert.Equal(t, 0, pushRows(t, db))
}

func TestFirebasePushSendNil(t *testing.T) {
	assert.Nil(t, FirebasePushSend(nil))
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// FCM을 가짜 전송으로 바꿔 메시지 모양, 500개 넘는 토큰, 실패 수를 본다.
func TestFirebasePushSend(t *testing.T) {
	var mu sync.Mutex
	sent := map[string]bool{}
	var last map[string]any
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		var req struct{ Message map[string]any }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		tok := req.Message["token"].(string)
		mu.Lock()
		sent[tok] = true
		last = req.Message
		mu.Unlock()
		status, body := 200, `{"name":"projects/p/messages/1"}`
		if strings.HasPrefix(tok, "bad") {
			status, body = 404, `{"error":{"status":"NOT_FOUND"}}`
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	app, err := firebase.NewApp(context.Background(), &firebase.Config{ProjectID: "p"}, option.WithHTTPClient(&http.Client{Transport: rt}))
	require.NoError(t, err)
	setPushClock(t, pushNoon)

	tokens := []string{"bad0"}
	for i := 1; i <= 500; i++ {
		tokens = append(tokens, "ok"+strconv.Itoa(i))
	}
	tokens = append(tokens, "bad501")
	failed, err := FirebasePushSend(app)(context.Background(), tokens, "title", "body", map[string]string{"kind": PushNewSong})
	require.NoError(t, err)
	assert.Equal(t, 2, failed)
	assert.Len(t, sent, 502)

	delete(last, "token")
	got, err := json.Marshal(last)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"data": {"kind": "NEW_SONG"},
		"notification": {"title": "title", "body": "body"},
		"android": {"priority": "high", "ttl": "30600s", "notification": {"sound": "default", "channel_id": "default-channel-id"}},
		"apns": {"headers": {"apns-priority": "10", "apns-expiration": "`+strconv.FormatInt(time.Date(2026, 12, 24, 21, 0, 0, 0, konoKST).Unix(), 10)+`"}, "payload": {"aps": {"alert": {"title": "title", "body": "body"}}}}
	}`, string(got))
}

func setPushClock(t *testing.T, now time.Time) {
	t.Helper()
	old := pushClock
	pushClock = func() time.Time { return now }
	t.Cleanup(func() { pushClock = old })
}

// 광고는 그날 21:00 KST에 만료된다(꺼진 폰이 밤에 받지 않게).
func TestPushExpiry(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 24, h, m, 0, 0, konoKST) }
	nine := at(21, 0)
	assert.Equal(t, nine, pushExpiry(at(12, 30)))
	assert.Equal(t, nine, pushExpiry(at(20, 59)))
	assert.False(t, pushExpiry(nine).After(nine))
	assert.Equal(t, nine, pushExpiry(at(12, 30).UTC()))
}

// 21:00 KST가 지나면 FCM에 닿지 않고 전부 실패로 돌려준다.
func TestFirebasePushSendAfterNine(t *testing.T) {
	called := false
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		called = true
		return nil, errors.New("must not send")
	})
	app, err := firebase.NewApp(context.Background(), &firebase.Config{ProjectID: "p"}, option.WithHTTPClient(&http.Client{Transport: rt}))
	require.NoError(t, err)
	setPushClock(t, time.Date(2026, 12, 24, 21, 0, 0, 0, konoKST))

	failed, err := FirebasePushSend(app)(context.Background(), []string{"a", "b"}, "t", "b", nil)
	assert.ErrorContains(t, err, "21:00")
	assert.Equal(t, 2, failed)
	assert.False(t, called)
}

func TestRunPushCommandExitCodes(t *testing.T) {
	ctx := context.Background()
	now := pushNoon
	var calls []sentPush
	send := fakeSend(&calls, 0, nil)

	// DB에 닿기 전에 끝나는 경우
	for _, args := range [][]string{nil, {"chart"}, {"newsong", "--dryrun"}, {"peer", "--dry-run", "x"}} {
		assert.Equal(t, 2, RunPushCommand(ctx, nil, nil, send, args, now), args)
	}
	assert.Equal(t, 0, RunPushCommand(ctx, nil, nil, nil, []string{"newsong"}, now))
	night := time.Date(2026, 12, 24, 23, 0, 0, 0, konoKST)
	for _, mode := range []string{"newsong", "peer"} {
		assert.Equal(t, 1, RunPushCommand(ctx, nil, nil, send, []string{mode}, night), mode)
	}

	db := pkg.NewTestPG(t)
	newSongFan(t, db, now)
	assert.Equal(t, 0, RunPushCommand(ctx, db, nil, nil, []string{"newsong", "--dry-run"}, now))
	assert.Equal(t, 0, pushRows(t, db))
	assert.Empty(t, calls)

	// 회원별 DB 실패(Skipped["error"])는 Job 실패로 올린다.
	_, err := db.Exec(`alter table notification_history add constraint no_push check (kind is null) not valid`)
	require.NoError(t, err)
	assert.Equal(t, 1, RunPushCommand(ctx, db, nil, send, []string{"newsong"}, now))
	assert.Empty(t, calls)

	_, err = db.Exec(`alter table notification_history drop constraint no_push`)
	require.NoError(t, err)
	assert.Equal(t, 0, RunPushCommand(ctx, db, nil, send, []string{"newsong"}, now))
	assert.Len(t, calls, 1)
}

// 전부 실패하면(인증·권한·FCM 장애) Job 실패.
func TestRunPushCommandAllFailed(t *testing.T) {
	db := pkg.NewTestPG(t)
	newSongFan(t, db, pushNoon)
	var calls []sentPush
	assert.Equal(t, 1, RunPushCommand(context.Background(), db, nil, fakeSend(&calls, 1, nil), []string{"newsong"}, pushNoon))
	assert.Len(t, calls, 1)
}

// 메시징 클라이언트를 못 만드는 app: 만들 때는 조용하고 보낼 때 에러.
func TestFirebasePushSendClientFails(t *testing.T) {
	for _, env := range []string{"FIREBASE_CONFIG", "GOOGLE_CLOUD_PROJECT", "GCLOUD_PROJECT"} {
		t.Setenv(env, "")
	}
	app, err := firebase.NewApp(context.Background(), &firebase.Config{}, option.WithHTTPClient(&http.Client{}))
	require.NoError(t, err)
	send := FirebasePushSend(app)
	assert.Equal(t, 2, RunPushCommand(context.Background(), nil, nil, send, []string{"bad"}, pushNoon))
	failed, err := send(context.Background(), []string{"a", "b"}, "t", "b", nil)
	assert.Error(t, err)
	assert.Equal(t, 2, failed)
}

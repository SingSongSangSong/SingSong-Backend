package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

	targets, err := pushTargets(context.Background(), db)
	require.NoError(t, err)
	require.Len(t, targets, 1)
	assert.Equal(t, ok, targets[0].MemberID)
	assert.Equal(t, []string{tok}, targets[0].Tokens)
}

func TestPushTargetsSkipSharedToken(t *testing.T) {
	db := pkg.NewTestPG(t)
	a, shared := addPushMember(t, db)
	own := addToken(t, db, a, true, false)
	b := addProviderMember(t, db, "Kakao")
	addConsent(t, db, b, true)
	_, err := db.Exec(`insert into member_device_token (member_id, device_token) values ($1, $2)`, b, shared)
	require.NoError(t, err)

	targets, err := pushTargets(context.Background(), db)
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

		st, err = RunNewSongPush(context.Background(), db, fakeSend(&calls, 0, nil), now, false)
		require.NoError(t, err)
		assert.Len(t, calls, 1)
		assert.Equal(t, 1, st.Skipped["already_today"])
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

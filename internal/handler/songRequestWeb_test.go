package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"

	"github.com/getsentry/sentry-go"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	senderA = "0123456789abcdef0123456789abcdef"
	senderB = "fedcba9876543210fedcba9876543210"
)

type requestWeb struct {
	t     *testing.T
	db    *sql.DB
	rdb   *redis.Client
	r     *gin.Engine
	owner int64
	now   time.Time
	mu    sync.Mutex
	push  []string
}

// newRequestWeb: 주인 선우의 열린 링크 Open0001 하나.
func newRequestWeb(t *testing.T, rdb *redis.Client) *requestWeb {
	db := pkg.NewTestPG(t)
	e := &requestWeb{t: t, db: db, rdb: rdb, now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)} // KST 21:00
	e.owner = insMember(t, db, "m@t.com", "KAKAO", "선우")
	addRequestLink(t, db, e.owner, "Open0001", "선우")
	clock := func() time.Time { return e.now }
	push := func(id int64, body string) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.push = append(e.push, fmt.Sprintf("%d %s", id, body))
	}
	gin.SetMode(gin.TestMode)
	e.r = gin.New()
	e.r.POST("/api/r/:code/songs", SongRequestSongs(db, rdb, clock))
	e.r.POST("/api/r/:code/requests", SongRequestSend(db, rdb, clock, push))
	return e
}

func (e *requestWeb) post(path, body, sender, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/r/"+path, strings.NewReader(body))
	if sender != "" {
		req.AddCookie(&http.Cookie{Name: "rq_sender", Value: sender})
	}
	req.Header.Set("CF-Connecting-IP", ip)
	rec := httptest.NewRecorder()
	e.r.ServeHTTP(rec, req)
	return rec
}

func (e *requestWeb) send(code string, song int64, nickname, sender, ip string) (int, string) {
	rec := e.post(code+"/requests", fmt.Sprintf(`{"songId":%d,"nickname":%q}`, song, nickname), sender, ip)
	return rec.Code, messageOf(rec)
}

func messageOf(rec *httptest.ResponseRecorder) string {
	var out struct{ Message string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Message
}

func (e *requestWeb) names(code, q string) []string {
	e.t.Helper()
	rec := e.post(code+"/songs", fmt.Sprintf(`{"q":%q}`, q), senderA, "1.1.1.1")
	require.Equal(e.t, http.StatusOK, rec.Code, rec.Body.String())
	var out struct {
		Data struct{ Songs []struct{ SongName string } }
	}
	require.NoError(e.t, json.Unmarshal(rec.Body.Bytes(), &out))
	names := []string{}
	for _, s := range out.Data.Songs {
		names = append(names, s.SongName)
	}
	return names
}

func addNamedSong(t *testing.T, db *sql.DB, name, artist string, number, likes int) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, song_number, melon_likes) values ($1,$2,$3,$4) returning song_info_id`,
		name, artist, number, likes).Scan(&id))
	return id
}

func deadRedis(t *testing.T) *redis.Client {
	rdb := redis.NewClient(&redis.Options{Addr: "localhost:1", MaxRetries: -1})
	t.Cleanup(func() { rdb.Close() })
	return rdb
}

func TestSongRequestSongs(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	addNamedSong(t, e.db, "멜론2위", "가수", 1, 200)
	addNamedSong(t, e.db, "멜론1위", "가수", 2, 300)
	gone := addNamedSong(t, e.db, "지운 곡", "가수", 3, 900)
	addNamedSong(t, e.db, "좋은 날", "아이유", 4, 0)
	addNamedSong(t, e.db, "좋은 날(MR)", "아이유", 5, 0)
	addNamedSong(t, e.db, "아이유 메들리", "합창단", 6, 0)
	goneIU := addNamedSong(t, e.db, "사라진 노래", "아이유", 7, 0)
	_, err := e.db.Exec(`update song_info set deleted_at = now() where song_info_id in ($1, $2)`, gone, goneIU)
	require.NoError(t, err)
	views := func() (n int) {
		require.NoError(t, e.db.QueryRow(`select view_count from song_request_link`).Scan(&n))
		return n
	}

	assert.Equal(t, []string{"아이유 메들리", "좋은 날"}, e.names("Open0001", "아이유"))
	assert.Equal(t, []string{"좋은 날"}, e.names("Open0001", "좋은 날"))
	assert.Equal(t, 0, views(), "search is not a view")

	assert.Equal(t, []string{"멜론1위", "멜론2위"}, e.names("Open0001", "")[:2])
	assert.Equal(t, 1, views())

	chart := []V2RedisChartResponse{}
	want := []string{}
	for i := 1; i <= 25; i++ {
		chart = append(chart, V2RedisChartResponse{Ranking: i, SongInfoId: 100 + i, SongName: fmt.Sprintf("차트%d", i), ArtistName: "가수"})
		if i <= 20 {
			want = append(want, fmt.Sprintf("차트%d", i))
		}
	}
	raw, _ := json.Marshal(chart)
	require.NoError(t, e.rdb.Set(t.Context(), "2026-12-22-21-Hot_Trend_MIXED_ALL", raw, 0).Err())
	assert.Equal(t, want, e.names("Open0001", " "))
}

func TestSongRequestSongsClosedAndLimited(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	assert.Equal(t, http.StatusNotFound, e.post("None0001/songs", `{}`, senderA, "9.9.9.9").Code)
	for i := 1; i <= 60; i++ {
		require.Equal(t, http.StatusOK, e.post("Open0001/songs", `{"q":"a"}`, senderA, "1.1.1.1").Code, i)
	}
	assert.Equal(t, http.StatusTooManyRequests, e.post("Open0001/songs", `{"q":"a"}`, senderA, "1.1.1.1").Code)
	assert.Equal(t, http.StatusOK, e.post("Open0001/songs", `{"q":"a"}`, senderA, "2.2.2.2").Code)
	_, err := e.db.Exec(`update song_request_link set is_open = false`)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, e.post("Open0001/songs", `{}`, senderA, "2.2.2.2").Code)
}

func TestSongRequestSongsRedisDown(t *testing.T) {
	e := newRequestWeb(t, deadRedis(t))
	addNamedSong(t, e.db, "좋은 날", "아이유", 4, 10)
	assert.Equal(t, []string{"좋은 날"}, e.names("Open0001", ""))
	assert.Equal(t, []string{"좋은 날"}, e.names("Open0001", "아이유"))
}

func TestSongRequestSend(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	a, b, c := addNamedSong(t, e.db, "좋은 날", "아이유", 1, 0), addNamedSong(t, e.db, "거리에서", "성시경", 2, 0), addNamedSong(t, e.db, "밤편지", "아이유", 3, 0)

	code, msg := e.send("Open0001", a, " 민수 ", senderA, "1.1.1.1")
	require.Equal(t, http.StatusOK, code, msg)
	assert.Equal(t, "보냈어요", msg)
	code, _ = e.send("Open0001", b, "  ", senderB, "1.1.1.1")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, 1, countRows(t, e.db, "song_request where nickname = '민수' and sender_key = $1", senderA))
	assert.Equal(t, 1, countRows(t, e.db, "song_request where nickname = '익명'"))
	first := fmt.Sprintf("%d 좋은 날 – 아이유", e.owner)
	assert.Equal(t, []string{first}, e.push, "one push per 10 minutes")

	key := fmt.Sprintf("songreq:push:%d", e.owner)
	ttl := e.rdb.TTL(t.Context(), key).Val()
	assert.True(t, ttl > 0 && ttl <= 10*time.Minute, "%v", ttl)
	require.NoError(t, e.rdb.Del(t.Context(), key).Err())
	_, _ = e.send("Open0001", c, "", senderA, "1.1.1.1")
	assert.Equal(t, []string{first, fmt.Sprintf("%d 밤편지 – 아이유", e.owner)}, e.push)
}

func TestSongRequestDoubleSend(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	song := addNamedSong(t, e.db, "좋은 날", "아이유", 1, 0)
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = e.send("Open0001", song, "민수", senderA, "1.1.1.1")
		}()
	}
	wg.Wait()
	assert.Equal(t, []int{200, 200}, codes)
	assert.Equal(t, 1, countRows(t, e.db, "song_request"))
	assert.Len(t, e.push, 1)

	_, err := e.db.Exec(`update song_request set created_at = now() - interval '40 days'`)
	require.NoError(t, err)
	code, _ := e.send("Open0001", song, "민수2", senderA, "1.1.1.1")
	assert.Equal(t, 200, code)
	assert.Equal(t, 1, countRows(t, e.db, "song_request where nickname = '민수2' and created_at > now() - interval '1 minute'"))
	assert.Equal(t, 1, countRows(t, e.db, "song_request"))
}

func TestSongRequestLimits(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	songs := []int64{}
	for i := 0; i < 12; i++ {
		songs = append(songs, addNamedSong(t, e.db, fmt.Sprintf("곡%d", i), "가수", i, 0))
	}
	other := insMember(t, e.db, "o@t.com", "KAKAO", "지은")
	addRequestLink(t, e.db, other, "Other001", "지은")

	for i := 0; i < 5; i++ {
		code, msg := e.send("Open0001", songs[i], "", senderA, "1.1.1.1")
		require.Equal(t, 200, code, msg)
	}
	code, msg := e.send("Open0001", songs[5], "", senderA, "1.1.1.1")
	assert.Equal(t, http.StatusTooManyRequests, code)
	assert.Equal(t, "오늘은 5곡까지 보낼 수 있어요", msg)
	code, _ = e.send("Other001", songs[5], "", senderA, "1.1.1.1")
	assert.Equal(t, 200, code, "another link has its own count")
	e.now = time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC) // KST 자정
	code, _ = e.send("Open0001", songs[5], "", senderA, "1.1.1.1")
	assert.Equal(t, 200, code, "next KST day")

	// 같은 분에 쿠키만 바꿔 11번
	for i := 0; i < 10; i++ {
		code, msg = e.send("Open0001", songs[6], "", fmt.Sprintf("%032x", i), "3.3.3.3")
		require.Equal(t, 200, code, msg)
	}
	code, msg = e.send("Open0001", songs[6], "", senderB, "3.3.3.3")
	assert.Equal(t, http.StatusTooManyRequests, code)
	assert.Equal(t, "잠시 후 다시 보내 주세요", msg)

	fill := func(age int) {
		_, err := e.db.Exec(`delete from song_request`)
		require.NoError(t, err)
		_, err = e.db.Exec(`insert into song_request (member_id, song_info_id, nickname, sender_key, created_at)
			select $1, $2, 'x', 's' || g, now() - $3 * interval '1 day' from generate_series(1, 200) g`, e.owner, songs[7], age)
		require.NoError(t, err)
	}
	fill(31)
	code, _ = e.send("Open0001", songs[8], "", senderB, "4.4.4.4")
	assert.Equal(t, 200, code, "old requests do not count")
	fill(1)
	code, msg = e.send("Open0001", songs[9], "", senderB, "4.4.4.4")
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "신청곡이 꽉 찼어요", msg)
}

func TestSongRequestSendRedisDown(t *testing.T) {
	e := newRequestWeb(t, deadRedis(t))
	code, msg := e.send("Open0001", insSong(t, e.db), "", senderA, "1.1.1.1")
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Equal(t, "잠시 후 다시 시도해 주세요", msg)
	assert.Zero(t, countRows(t, e.db, "song_request"))
}

func TestSongRequestBlocked(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	_, err := e.db.Exec(`insert into song_request_block values ($1, $2)`, e.owner, senderA)
	require.NoError(t, err)
	code, msg := e.send("Open0001", insSong(t, e.db), "", senderA, "1.1.1.1")
	assert.Equal(t, 200, code)
	assert.Equal(t, "보냈어요", msg)
	assert.Zero(t, countRows(t, e.db, "song_request"))
	assert.Empty(t, e.push)
}

func TestSongRequestClosedLink(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	song := insSong(t, e.db)
	closed := func(code string) {
		t.Helper()
		status, msg := e.send(code, song, "", senderA, "1.1.1.1")
		assert.Equal(t, http.StatusNotFound, status)
		assert.Equal(t, "지금은 신청을 받지 않아요", msg)
	}
	closed("None0001")
	status, _ := callKeep(t, SongRequestLinkRotate(e.db), e.owner, "POST", "/", "")
	require.Equal(t, 200, status)
	closed("Open0001")
	_, err := e.db.Exec(`update song_request_link set code = 'Shut0001', is_open = false`)
	require.NoError(t, err)
	closed("Shut0001")
	assert.Zero(t, countRows(t, e.db, "song_request"))
}

func TestSongRequestSenderCookie(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	song := insSong(t, e.db)
	for _, sent := range []string{"", "abc", strings.Repeat("z", 32), strings.ToUpper(senderA)} {
		rec := e.post("Open0001/requests", fmt.Sprintf(`{"songId":%d}`, song), sent, "1.1.1.1")
		require.Equal(t, 200, rec.Code, rec.Body.String())
		cs := rec.Result().Cookies()
		require.Len(t, cs, 1, "%q", sent)
		ck := cs[0]
		assert.Equal(t, "rq_sender", ck.Name)
		assert.Regexp(t, `^[0-9a-f]{32}$`, ck.Value)
		assert.True(t, ck.HttpOnly && ck.Secure)
		assert.Equal(t, http.SameSiteLaxMode, ck.SameSite)
		assert.Equal(t, "/api/r", ck.Path)
		assert.Equal(t, 31536000, ck.MaxAge)
		assert.Equal(t, 1, countRows(t, e.db, "song_request where sender_key = $1", ck.Value))
	}
	assert.Equal(t, 4, countRows(t, e.db, "song_request where sender_key ~ '^[0-9a-f]{32}$'"))
	rec := e.post("Open0001/requests", fmt.Sprintf(`{"songId":%d}`, song), senderA, "1.1.1.1")
	assert.Empty(t, rec.Result().Cookies())
}

func TestSongRequestBadInput(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	song := insSong(t, e.db)
	gone := addNamedSong(t, e.db, "지운 곡", "가수", 3, 0)
	_, err := e.db.Exec(`update song_info set deleted_at = now() where song_info_id = $1`, gone)
	require.NoError(t, err)
	big := strings.Repeat("a", 5000)
	for i, tc := range [][2]string{
		{"requests", fmt.Sprintf(`{"songId":%d,"nickname":"가나다라마바사아자"}`, song)},
		{"requests", `{"songId":99999999}`},
		{"requests", fmt.Sprintf(`{"songId":%d}`, gone)},
		{"requests", `{"songId":0}`},
		{"requests", `{`},
		{"requests", fmt.Sprintf(`{"songId":%d,"x":%q}`, song, big)},
		{"songs", fmt.Sprintf(`{"x":%q}`, big)},
		{"songs", fmt.Sprintf(`{"q":%q}`, strings.Repeat("가", 51))},
	} {
		rec := e.post("Open0001/"+tc[0], tc[1], senderA, fmt.Sprintf("1.1.1.%d", i))
		assert.Equal(t, http.StatusBadRequest, rec.Code, "%d %s", i, rec.Body.String())
		assert.NotRegexp(t, `ERROR|SQLSTATE|json|http:`, rec.Body.String())
	}
	assert.Zero(t, countRows(t, e.db, "song_request"))
}

func (e *requestWeb) get(path, userAgent string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/api/r/"+path, nil)
	req.Header.Set("User-Agent", userAgent)
	rec := httptest.NewRecorder()
	e.r.ServeHTTP(rec, req)
	return rec
}

func TestSongRequestPage(t *testing.T) {
	e := newRequestWeb(t, deadRedis(t))
	e.r.GET("/api/r/:code", SongRequestPage(e.db))
	rec := e.get("Open0001", "")
	body := rec.Body.String()
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	require.Len(t, rec.Result().Cookies(), 1)
	assert.Equal(t, "rq_sender", rec.Result().Cookies()[0].Name)
	assert.Contains(t, body, "<title>선우에게 노래 신청하기</title>")
	assert.Contains(t, body, `<meta property="og:title" content="선우에게 노래 신청하기">`)
	assert.Contains(t, body, `<meta property="og:description" content="설치 없이 한 곡 골라 주세요">`)
	assert.Contains(t, body, `<meta name="robots" content="noindex">`)
	assert.Equal(t, 1, countRows(t, e.db, "song_request_link where view_count = 0"), "opening the page alone is not a view")

	_, err := e.db.Exec(`update song_request_link set display_name = '<b>x</b>'`)
	require.NoError(t, err)
	assert.NotContains(t, e.get("Open0001", "").Body.String(), "<b>x</b>")

	_, err = e.db.Exec(`update song_request_link set display_name = '선우', is_open = false`)
	require.NoError(t, err)
	for _, code := range []string{"Open0001", "None0001"} {
		rec = e.get(code, "")
		assert.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
		assert.Contains(t, rec.Body.String(), "지금은 신청을 받지 않아요")
		assert.Contains(t, rec.Body.String(), "/api/r/"+code+"/app")
		assert.NotContains(t, rec.Body.String(), "선우")
	}
}

func TestSongRequestStore(t *testing.T) {
	e := newRequestWeb(t, deadRedis(t))
	e.r.GET("/api/r/:code/app", SongRequestStore(e.db))
	for ua, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) KAKAOTALK": "https://apps.apple.com/app/id6847138552",
		"Mozilla/5.0 (Linux; Android 16; SM-S931N) Instagram":              "https://play.google.com/store/apps/details?id=com.singsongsangsong_frontend",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)":                  "https://linktr.ee/singsong7",
	} {
		rec := e.get("Open0001/app", ua)
		assert.Equal(t, http.StatusFound, rec.Code)
		assert.Equal(t, want, rec.Header().Get("Location"))
	}
	assert.Equal(t, 1, countRows(t, e.db, "song_request_link where store_click_count = 3"))
	assert.Equal(t, http.StatusFound, e.get("None0001/app", "").Code)
}

// 한 사람이 쿠키를 버려 가며 남의 링크를 200개로 채우지 못한다.
func TestSongRequestDailyPerIP(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	song := insSong(t, e.db)
	for i := 0; i < 50; i++ {
		e.now = e.now.Add(10 * time.Second)
		code, msg := e.send("Open0001", song, "", fmt.Sprintf("%032x", i), "6.6.6.6")
		require.Equal(t, 200, code, "%d %s", i, msg)
	}
	e.now = e.now.Add(time.Minute)
	code, _ := e.send("Open0001", song, "", senderA, "6.6.6.6")
	assert.Equal(t, http.StatusTooManyRequests, code)
	code, _ = e.send("Open0001", song, "", senderA, "7.7.7.7")
	assert.Equal(t, 200, code, "a real friend still gets in")
}

// 하루 5곡은 보낸 횟수가 아니라 곡 수다: 응답을 못 받아 다시 보낸 것은 세지 않는다.
func TestSongRequestResendIsFree(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	for i := 0; i < 5; i++ {
		song := addNamedSong(t, e.db, fmt.Sprintf("곡%d", i), "가수", i, 0)
		for _, ip := range []string{"1.1.1.1", "2.2.2.2"} {
			code, msg := e.send("Open0001", song, "", senderA, ip)
			require.Equal(t, 200, code, "%d %s", i, msg)
		}
	}
	code, _ := e.send("Open0001", addNamedSong(t, e.db, "여섯", "가수", 9, 0), "", senderA, "3.3.3.3")
	assert.Equal(t, http.StatusTooManyRequests, code)
}

func TestSongRequestControlCharacters(t *testing.T) {
	e := newRequestWeb(t, pkg.NewTestRedis(t))
	e.r.GET("/api/r/:code", SongRequestPage(e.db))
	assert.Equal(t, http.StatusOK, e.post("Open0001/songs", `{"q":"a\u0000b"}`, senderA, "1.1.1.1").Code)
	for _, code := range []string{"%00", "%ff", "abc"} {
		assert.Equal(t, http.StatusNotFound, e.get(code, "").Code, code)
	}
}

type sentEvents struct{ n int }

func (s *sentEvents) Flush(time.Duration) bool       { return true }
func (s *sentEvents) Configure(sentry.ClientOptions) {}
func (s *sentEvents) SendEvent(*sentry.Event)        { s.n++ }

// 검색 도중 화면을 닫으면 요청이 취소된다. 오류가 아니므로 기록하지 않는다.
func TestWebFailSkipsCancelled(t *testing.T) {
	sent := &sentEvents{}
	client, err := sentry.NewClient(sentry.ClientOptions{Dsn: "https://key@example.invalid/1", Transport: sent})
	require.NoError(t, err)
	for i, want := range []int{1, 1} {
		c, rec := pkg.NewTestGinContext("POST", "/", "")
		c.Set("sentry", sentry.NewHub(client, sentry.NewScope()))
		if i == 1 {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			c.Request = c.Request.WithContext(ctx)
		}
		webFail(c, errors.New("boom"))
		assert.Equal(t, want, sent.n, i)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	}
}

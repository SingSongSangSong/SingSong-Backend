package handler

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roomEnv struct {
	t       *testing.T
	db      *sql.DB
	r       *gin.Engine
	now     time.Time
	host    int64
	code    string
	hostKey string
}

// newRoomEnv: 게스트 선우가 연 방 하나. KST 21:00.
func newRoomEnv(t *testing.T, rdb *redis.Client) *roomEnv {
	db := pkg.NewTestPG(t)
	e := &roomEnv{t: t, db: db, now: roomNow}
	clock := func() time.Time { return e.now }
	gin.SetMode(gin.TestMode)
	e.r = gin.New()
	e.r.GET("/api/room/:code", RoomPage(db, rdb, clock))
	e.r.GET("/api/room/:code/app", RoomStore(db))
	e.r.GET("/api/room/:code/state", RoomStateGet(db, rdb, clock))
	e.r.POST("/api/room/:code/join", RoomJoin(db, rdb, clock))
	e.r.POST("/api/room/:code/act", RoomAct(db, rdb, clock))
	e.r.POST("/api/room/:code/songs", RoomSongs(db, rdb, clock))
	e.host = insMember(t, db, "guest", "Anonymous", "Anonymous")
	code, room := e.open(e.host, "선우")
	require.Equal(t, 200, code)
	e.code, e.hostKey = room.Code, room.HostKey
	return e
}

type openedRoom struct{ Code, HostKey string }

func (e *roomEnv) open(memberID int64, name string) (int, openedRoom) {
	e.t.Helper()
	c, rec := pkg.NewTestGinContext("POST", "/", fmt.Sprintf(`{"name":%q}`, name))
	c.Set("memberId", memberID)
	RoomOpen(e.db, func() time.Time { return e.now })(c)
	var out struct{ Data openedRoom }
	require.NoError(e.t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	return rec.Code, out.Data
}

// phone is one browser with its own cookie.
type phone struct {
	e   *roomEnv
	key string
	ip  string
}

func (e *roomEnv) phone(n int) *phone {
	return &phone{e: e, key: fmt.Sprintf("%032x", n), ip: "1.1.1.1"}
}

func (p *phone) call(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/room/"+path, strings.NewReader(body))
	req.Header.Set("CF-Connecting-IP", p.ip)
	if p.key != "" {
		req.AddCookie(&http.Cookie{Name: "room_key", Value: p.key})
	}
	rec := httptest.NewRecorder()
	p.e.r.ServeHTTP(rec, req)
	return rec
}

type seenRoom struct {
	V      string
	Me     int
	Host   bool
	Closed bool
	People []struct {
		ID   int
		Name string
	}
	Songs []struct {
		ID     int
		SongID int64 `json:"songId"`
		Number int
		Name   string
		Singer string
		By     string
		Mine   bool
		Booked bool
	}
	Order []string
	Game  *struct {
		ID    int
		Phase string
	}
}

func (p *phone) post(path, body string) (int, string, seenRoom) {
	p.e.t.Helper()
	rec := p.call("POST", p.e.code+"/"+path, body)
	var out struct {
		Message string
		Data    seenRoom
	}
	require.NoError(p.e.t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	return rec.Code, out.Message, out.Data
}

func (p *phone) join(name string) seenRoom {
	p.e.t.Helper()
	code, msg, room := p.post("join", fmt.Sprintf(`{"name":%q}`, name))
	require.Equal(p.e.t, 200, code, msg)
	return room
}

func (p *phone) joinHost() seenRoom {
	p.e.t.Helper()
	code, msg, room := p.post("join", fmt.Sprintf(`{"hostKey":%q}`, p.e.hostKey))
	require.Equal(p.e.t, 200, code, msg)
	return room
}

func (p *phone) add(songID int64) (int, string, seenRoom) {
	return p.post("act", fmt.Sprintf(`{"type":"add","songId":%d}`, songID))
}

func TestRoomOpen(t *testing.T) {
	e := newRoomEnv(t, deadRedis(t))
	assert.Regexp(t, `^[2-9A-HJKMNP-Z]{6}$`, e.code)
	assert.Regexp(t, `^[0-9a-f]{32}$`, e.hostKey)
	assert.Equal(t, 1, countRows(t, e.db, "room where closes_at = '2026-12-24 06:00+09'"))

	_, again := e.open(e.host, "딴이름")
	assert.Equal(t, openedRoom{e.code, e.hostKey}, again, "my open room comes back")

	code, _ := e.open(e.host, "   ")
	assert.Equal(t, 400, code)
	code, _ = e.open(e.host, "가나다라마바사아자")
	assert.Equal(t, 400, code)

	for i := 2; i <= 10; i++ {
		_, err := e.db.Exec(`update room set closes_at = $1`, e.now)
		require.NoError(t, err)
		code, room := e.open(e.host, "선우")
		require.Equal(t, 200, code, i)
		require.NotEqual(t, e.code, room.Code)
	}
	_, err := e.db.Exec(`update room set closes_at = $1`, e.now)
	require.NoError(t, err)
	code, _ = e.open(e.host, "선우")
	assert.Equal(t, http.StatusTooManyRequests, code)

	e.now = e.now.AddDate(0, 0, 61)
	code, _ = e.open(e.host, "선우")
	assert.Equal(t, 200, code)
	assert.Equal(t, 1, countRows(t, e.db, "room"), "rooms older than 60 days are gone")
}

func TestRoomOpenTwiceAtOnce(t *testing.T) {
	e := newRoomEnv(t, deadRedis(t))
	other := insMember(t, e.db, "o@t.com", "KAKAO", "지은")
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { e.open(other, "지은") })
	}
	wg.Wait()
	assert.Equal(t, 1, countRows(t, e.db, "room where host_member_id = $1", other))
}

func TestRoomMine(t *testing.T) {
	e := newRoomEnv(t, deadRedis(t))
	mine := func(id int64) string {
		c, rec := pkg.NewTestGinContext("GET", "/", "")
		c.Set("memberId", id)
		RoomMine(e.db, func() time.Time { return e.now })(c)
		require.Equal(t, 200, rec.Code)
		return rec.Body.String()
	}
	assert.Contains(t, mine(e.host), e.code)
	assert.Contains(t, mine(e.host), e.hostKey)
	assert.Contains(t, mine(e.host+1), `"data":null`)
	e.now = e.now.Add(9 * time.Hour)
	assert.Contains(t, mine(e.host), `"data":null`, "over at 6")
}

func TestRoomJoin(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	minsu, stranger := e.phone(2), e.phone(9)
	host := e.phone(1).joinHost()
	assert.True(t, host.Host)
	assert.Equal(t, 1, host.Me)

	assert.Equal(t, 2, minsu.join(" 민수 ").Me)
	assert.Equal(t, 2, minsu.join("").Me, "the same phone needs no name")
	assert.Equal(t, http.StatusUnauthorized, stranger.call("GET", e.code+"/state", "").Code)
	code, msg, _ := stranger.post("act", `{"type":"order"}`)
	assert.Equal(t, http.StatusUnauthorized, code, msg)
	code, _, _ = stranger.post("songs", `{}`)
	assert.Equal(t, http.StatusUnauthorized, code)

	code, msg, _ = stranger.post("join", `{"name":"가나다라마바사아자"}`)
	assert.Equal(t, 400, code)
	assert.Equal(t, "이름은 8자까지예요", msg)
	code, _, _ = stranger.post("join", `{"name":"x","hostKey":"0123"}`)
	assert.Equal(t, 403, code, "a wrong host key is refused")

	lower := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/room/"+strings.ToLower(e.code)+"/state", nil)
	req.AddCookie(&http.Cookie{Name: "room_key", Value: minsu.key})
	e.r.ServeHTTP(lower, req)
	assert.Equal(t, 200, lower.Code)

	assert.True(t, e.phone(5).joinHost().Host, "the app's own browser takes the seat")
	assert.Equal(t, http.StatusUnauthorized, e.phone(1).call("GET", e.code+"/state", "").Code)

	host5 := e.phone(5)
	code, msg, _ = host5.post("act", `{"type":"kick","to":2}`)
	require.Equal(t, 200, code, msg)
	assert.Equal(t, 403, minsu.call("GET", e.code+"/state", "").Code)
	code, _, _ = minsu.post("act", `{"type":"order"}`)
	assert.Equal(t, 403, code)
}

func TestRoomCookie(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	for i, sent := range []string{"", "abc", strings.Repeat("Z", 32)} {
		p := &phone{e: e, key: sent, ip: "1.1.1.1"}
		rec := p.call("POST", e.code+"/join", fmt.Sprintf(`{"name":"손님%d"}`, i))
		require.Equal(t, 200, rec.Code, rec.Body.String())
		cs := rec.Result().Cookies()
		require.Len(t, cs, 1, "%q", sent)
		assert.Regexp(t, `^[0-9a-f]{32}$`, cs[0].Value)
		assert.True(t, cs[0].HttpOnly && cs[0].Secure)
		assert.Equal(t, http.SameSiteLaxMode, cs[0].SameSite)
		assert.Equal(t, "/api/room", cs[0].Path)
		assert.NotContains(t, rec.Body.String(), cs[0].Value)
		assert.NotContains(t, rec.Body.String(), e.hostKey)
		assert.Equal(t, 1, countRows(t, e.db, "room where state::text like '%' || $1 || '%'", cs[0].Value))
	}
}

func TestRoomSongsAndActs(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	song := addNamedSong(t, e.db, "좋은 날", "아이유", 33393, 5)
	gone := addNamedSong(t, e.db, "지운 곡", "가수", 3, 0)
	_, err := e.db.Exec(`update song_info set deleted_at = now() where song_info_id = $1`, gone)
	require.NoError(t, err)
	host, minsu := e.phone(1), e.phone(2)
	host.joinHost()
	minsu.join("민수")

	rec := minsu.call("POST", e.code+"/songs", `{"q":"아이유"}`)
	assert.Contains(t, rec.Body.String(), `"songNumber":33393`)
	assert.Equal(t, 200, minsu.call("POST", e.code+"/songs", `{"q":"a\u0000b"}`).Code)

	code, msg, room := minsu.add(song)
	require.Equal(t, 200, code, msg)
	require.Len(t, room.Songs, 1)
	assert.Equal(t, 33393, room.Songs[0].Number)
	assert.Equal(t, "민수", room.Songs[0].By)
	assert.True(t, room.Songs[0].Mine)
	code, msg, _ = host.add(song)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "이미 있어요", msg)
	for _, id := range []int64{gone, 0, 99999999} {
		code, msg, _ = host.add(id)
		assert.Equal(t, 400, code)
		assert.Equal(t, "없는 노래예요", msg)
	}
	big := strings.Repeat("a", 5000)
	for _, body := range [][2]string{{"act", "{"}, {"act", `{"type":"` + big + `"}`}, {"songs", fmt.Sprintf(`{"q":%q}`, strings.Repeat("가", 51))}} {
		rec := minsu.call("POST", e.code+"/"+body[0], body[1])
		assert.Equal(t, 400, rec.Code)
		assert.NotRegexp(t, `ERROR|SQLSTATE|json|http:`, rec.Body.String())
	}
}

func TestRoomConcurrentAdd(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	ids := []int64{}
	for i := range 8 {
		ids = append(ids, addNamedSong(t, e.db, fmt.Sprint("곡", i), "가수", i, 0))
		e.phone(i + 2).join("손님")
	}
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() { e.phone(i + 2).add(id) })
	}
	wg.Wait()
	assert.Len(t, e.phone(2).join("").Songs, 8)
}

func TestRoomStateVersion(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	minsu, jieun := e.phone(2), e.phone(3)
	minsu.join("민수")
	v := jieun.join("지은").V
	assert.Equal(t, 204, minsu.call("GET", e.code+"/state?v="+v, "").Code)
	_, _, room := jieun.post("act", `{"type":"order"}`)
	assert.NotEqual(t, v, room.V)
	assert.Equal(t, 200, minsu.call("GET", e.code+"/state?v="+v, "").Code)
	assert.Equal(t, 204, minsu.call("GET", e.code+"/state?v="+room.V, "").Code)

	e.now = e.now.Add(61 * time.Second)
	rec := minsu.call("GET", e.code+"/state?v="+room.V, "")
	assert.Equal(t, 200, rec.Code, "an abandoned game ends on the next look")
	assert.Contains(t, rec.Body.String(), `"game":null`)
}

func TestRoomClosed(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	song := addNamedSong(t, e.db, "좋은 날", "아이유", 33393, 5)
	host, minsu, stranger := e.phone(1), e.phone(2), e.phone(3)
	host.joinHost()
	v := minsu.join("민수").V
	_, _, room := minsu.add(song)
	v = room.V

	code, msg, _ := minsu.post("act", `{"type":"end"}`)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "방 연 사람만 할 수 있어요", msg)

	e.now = e.now.Add(9 * time.Hour) // 저절로 끝남
	rec := minsu.call("GET", e.code+"/state?v="+v, "")
	assert.Equal(t, 200, rec.Code, "the page learns the room is over")
	assert.Contains(t, rec.Body.String(), `"closed":true`)
	e.now = e.now.Add(-9 * time.Hour)

	code, msg, room = host.post("act", `{"type":"end"}`)
	require.Equal(t, 200, code, msg)
	assert.True(t, room.Closed)

	rec = stranger.call("GET", e.code+"/state", "")
	assert.Equal(t, 200, rec.Code, "the list needs no name")
	assert.Contains(t, rec.Body.String(), "좋은 날")
	assert.NotContains(t, rec.Body.String(), "민수")
	assert.Contains(t, minsu.call("GET", e.code+"/state", "").Body.String(), "민수")
	for _, path := range []string{"act", "songs", "join"} {
		code, msg, _ = minsu.post(path, `{"type":"order","name":"민수"}`)
		assert.Equal(t, http.StatusConflict, code, path)
		assert.Equal(t, "끝난 방이에요", msg)
	}

	e.now = e.now.AddDate(0, 0, 7).Add(time.Second)
	assert.Equal(t, 404, stranger.call("GET", e.code+"/state", "").Code)
	assert.Equal(t, 404, stranger.call("GET", e.code, "").Code)
}

func TestRoomLimits(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	minsu, jieun := e.phone(2), e.phone(3)
	minsu.join("민수")
	jieun.join("지은")
	for i := range 30 {
		code, msg, _ := minsu.post("act", `{"type":"remove"}`)
		require.Equal(t, 200, code, "%d %s", i, msg)
	}
	code, _, _ := minsu.post("act", `{"type":"remove"}`)
	assert.Equal(t, 429, code)
	code, _, _ = jieun.post("act", `{"type":"remove"}`)
	assert.Equal(t, 200, code, "one busy phone does not stop the others")

	for i := range 120 {
		require.Equal(t, 200, minsu.call("POST", e.code+"/songs", `{"q":"a"}`).Code, i)
	}
	assert.Equal(t, 200, jieun.call("POST", e.code+"/songs", `{"q":"a"}`).Code, "같은 와이파이의 친구는 계속 찾는다")
	assert.Equal(t, 429, minsu.call("POST", e.code+"/songs", `{"q":"a"}`).Code)

	guesser := e.phone(8)
	guesser.ip = "6.6.6.6"
	for i := range 30 {
		require.Equal(t, 404, guesser.call("GET", "ZZZZZ2", "").Code, i)
	}
	assert.Equal(t, 429, guesser.call("GET", e.code, "").Code, "even a right code is refused now")
	minsu.ip = "6.6.6.6"
	assert.Equal(t, 200, minsu.call("GET", e.code+"/state", "").Code, "someone in the room is not stopped by a stranger on the same wifi")
	assert.Equal(t, 200, minsu.call("GET", e.code, "").Code)
	jieun.ip = "6.6.6.6"
	code, _, _ = jieun.post("act", `{"type":"remove"}`)
	assert.Equal(t, 200, code)
	assert.Equal(t, 200, minsu.call("GET", e.code, "").Code)
	e.now = e.now.Add(time.Minute)
	assert.Equal(t, 200, guesser.call("GET", e.code, "").Code)
}

func TestRoomRedisDown(t *testing.T) {
	e := newRoomEnv(t, deadRedis(t))
	song := addNamedSong(t, e.db, "좋은 날", "아이유", 4, 10)
	minsu := e.phone(2)
	minsu.join("민수")
	assert.Equal(t, 200, minsu.call("POST", e.code+"/songs", `{}`).Code)
	code, msg, _ := minsu.add(song)
	assert.Equal(t, 200, code, msg)
}

// 응답 없는 Redis가 방을 멈추면 안 된다.
func TestRoomRedisHangs(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { l.Close() })
	rdb := redis.NewClient(&redis.Options{Addr: l.Addr().String()})
	t.Cleanup(func() { rdb.Close() })
	e := newRoomEnv(t, rdb)
	minsu := e.phone(2)
	start := time.Now()
	minsu.join("민수")
	assert.Equal(t, 200, minsu.call("POST", e.code+"/songs", `{}`).Code)
	assert.Less(t, time.Since(start), 3*time.Second)
}

func TestRoomPage(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	p := &phone{e: e, ip: "1.1.1.1"}
	rec := p.call("GET", e.code, "")
	body := rec.Body.String()
	assert.Equal(t, 200, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Contains(t, body, "<title>선우의 코노 방</title>")
	assert.Contains(t, body, `<meta property="og:title" content="선우의 코노 방">`)
	assert.Contains(t, body, `<meta name="robots" content="noindex">`)
	assert.NotContains(t, body, e.hostKey)
	assert.Contains(t, body, `day = "2026년 12월 23일"`, "카드에 쓰는 날짜")
	require.Len(t, rec.Result().Cookies(), 1, "들어가기 응답이 끊겨도 다시 누르면 같은 자리")
	p.key = rec.Result().Cookies()[0].Value
	assert.Empty(t, p.call("GET", e.code, "").Result().Cookies())
	assert.Equal(t, 2, p.join("민수").Me)
	assert.Equal(t, 2, p.join("민수").Me)
	p.key = ""

	for _, code := range []string{"ZZZZZZ", "%00", "%ff", "abc"} {
		rec = p.call("GET", code, "")
		assert.Equal(t, 404, rec.Code, code)
		assert.Contains(t, rec.Body.String(), "없는 방이에요")
		assert.NotContains(t, rec.Body.String(), "선우")
	}

	_, err := e.db.Exec(`update room set created_at = '2026-12-31 15:30+00'`)
	require.NoError(t, err)
	assert.Contains(t, p.call("GET", e.code, "").Body.String(), `day = "2027년 1월 1일"`, "한국 날짜")

	_, err = e.db.Exec(`update room set state = jsonb_set(state, '{people,0,name}', '"<b>x</b>"')`)
	require.NoError(t, err)
	assert.NotContains(t, p.call("GET", e.code, "").Body.String(), "<b>x</b>")
}

func TestRoomStore(t *testing.T) {
	e := newRoomEnv(t, deadRedis(t))
	rec := e.phone(1).call("GET", e.code+"/app", "")
	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "https://linktr.ee/singsong7", rec.Header().Get("Location"))
	assert.Equal(t, 1, countRows(t, e.db, "room where store_click_count = 1"))
	assert.Equal(t, http.StatusFound, e.phone(1).call("GET", "%ff/app", "").Code)
}

func TestWithdrawDeletesRooms(t *testing.T) {
	rdb := pkg.NewTestRedis(t)
	e := newRoomEnv(t, rdb)
	other := insMember(t, e.db, "o@t.com", "KAKAO", "지은")
	e.open(other, "지은")
	code, _ := callKeep(t, Withdraw(e.db, rdb, nil), e.host, "POST", "/", `{"refreshToken":"x"}`)
	require.Equal(t, 200, code)
	assert.Zero(t, countRows(t, e.db, "room where host_member_id = $1", e.host))
	assert.Equal(t, 1, countRows(t, e.db, "room where host_member_id = $1", other))
}

func TestNewRoomCode(t *testing.T) {
	seen, re := map[string]bool{}, regexp.MustCompile(`^[2-9A-HJKMNP-Z]{6}$`)
	for range 1000 {
		c := newRoomCode()
		require.Regexp(t, re, c)
		require.False(t, seen[c], c)
		seen[c] = true
	}
}

var (
	hangulText = regexp.MustCompile(`[가-힣]`)
	textSlot   = regexp.MustCompile(`\{\w+`)
)

// Everything the page can show is in room_text.json, in every language with the same slots.
func TestRoomText(t *testing.T) {
	slots := func(s string) []string {
		got := textSlot.FindAllString(s, -1)
		slices.Sort(got)
		return slices.Compact(got)
	}
	for _, lang := range singLangs {
		require.Len(t, roomText[lang], len(roomText["en"]), lang)
		for ko, text := range roomText[lang] {
			assert.NotEmpty(t, text, "%s %s", lang, ko)
			assert.NotRegexp(t, hangulText, text, "%s %s", lang, ko)
			assert.Equal(t, slots(ko), slots(text), "%s %s", lang, ko)
		}
	}

	assert.NotRegexp(t, `[\s,(]t = `, roomHTML, "a variable named t hides the function t")
	used := map[string]bool{}
	page := roomHTML
	for _, re := range []string{`call \.T "((?:[^"\\]|\\.)*)"`, "call \\.T `([^`]*)`", `\bt\('([^']*)'`} {
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(page, -1) {
			used[m[1]] = true
		}
		page = regexp.MustCompile(re).ReplaceAllString(page, "")
	}
	page = strings.ReplaceAll(page, "/끝난/.test(r.message)", "") // 서버의 말을 그대로 본다
	for _, line := range strings.Split(page, "\n") {
		code := regexp.MustCompile(`(^|\s)//.*`).ReplaceAllString(line, "")
		assert.NotRegexp(t, hangulText, code, "written on the page without t()")
	}

	number := regexp.MustCompile(`%d`)
	for _, src := range []string{roomSource, roomWebSource} {
		src = regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(src, "")
		for _, m := range regexp.MustCompile(`"([^"\n]*[가-힣][^"\n]*)"`).FindAllStringSubmatch(src, -1) {
			if m[1] != "2006년 1월 2일" {
				used[number.ReplaceAllString(m[1], "{n}")] = true
			}
		}
	}
	used[webRetryText] = true
	for ko := range used {
		if hangulText.MatchString(ko) {
			assert.Contains(t, roomText["en"], ko)
		}
	}
	for ko := range roomText["en"] {
		assert.True(t, used[ko], "nobody says %q", ko)
	}
}

//go:embed room.go
var roomSource string

//go:embed roomWeb.go
var roomWebSource string

func TestRoomPageLang(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	for _, tc := range []struct{ query, header, html, title string }{
		{"", "", "ko", "선우의 코노 방"}, // 카카오톡 미리보기
		{"", "ko-KR,ko;q=0.9,en;q=0.8", "ko", "선우의 코노 방"},
		{"", "en-US,ko;q=0.5", "en", ""},
		{"", "fr-FR", "en", ""},
		{"?lang=th", "ko-KR", "th", ""},
		{"?lang=ko", "en-US", "ko", "선우의 코노 방"},
		{"?lang=xx", "vi", "vi", ""},
		{"", "zh-HK,zh;q=0.9", "zh-TW", ""},
		{"?lang=zh", "ko-KR", "zh", ""},
		{"", "ja-JP", "ja", ""},
	} {
		req := httptest.NewRequest("GET", "/api/room/"+e.code+tc.query, nil)
		req.Header.Set("Accept-Language", tc.header)
		rec := httptest.NewRecorder()
		e.r.ServeHTTP(rec, req)
		body := rec.Body.String()
		assert.Contains(t, body, `<html lang="`+tc.html+`">`, tc)
		if tc.title == "" {
			tc.title = strings.Replace(roomText[tc.html]["{name}의 코노 방"], "{name}", "선우", 1)
		}
		_, title, _ := strings.Cut(body, "<title>")
		title, _, _ = strings.Cut(title, "</title>")
		assert.Equal(t, tc.title, html.UnescapeString(title), tc)
	}
}

// The songs of a room are saved as they are filed; a page in another language gets the names it can read.
func TestRoomSongNamesByLang(t *testing.T) {
	e := newRoomEnv(t, pkg.NewTestRedis(t))
	known := addSong(t, e.db, "봄날", "방탄소년단", 46562, nil, roomNow, false)
	plain := addSong(t, e.db, "이름없음", "가수", 2, nil, roomNow, false)
	_, err := e.db.Exec(`insert into song_foreign_name (song_info_id, name_en, name_roman, artist_en) values ($1, 'Spring Day', 'bomnal', 'BTS')`, known)
	require.NoError(t, err)
	p := e.phone(1)
	p.join("Ann")
	p.add(known)
	code, _, room := p.post("act?lang=en", fmt.Sprintf(`{"type":"add","songId":%d}`, plain))
	require.Equal(t, 200, code)
	names := func(r seenRoom) (out []string) {
		for _, s := range r.Songs {
			out = append(out, s.Name+"|"+s.Singer)
		}
		return out
	}
	assert.Equal(t, []string{"Spring Day|BTS · 봄날 (bomnal)", "이름없음|가수"}, names(room))
	_, _, room = p.post("act", `{"type":"order"}`)
	assert.Equal(t, []string{"봄날|방탄소년단", "이름없음|가수"}, names(room), "old pages and Korean pages")

	found := p.call("POST", e.code+"/songs?lang=th", `{"q":"봄날"}`).Body.String()
	assert.Contains(t, found, `"songName":"Spring Day"`)
	assert.Contains(t, found, `"singerName":"BTS · 봄날 (bomnal)"`)
	assert.Contains(t, p.call("POST", e.code+"/songs", `{"q":"봄날"}`).Body.String(), `"songName":"봄날"`)
}

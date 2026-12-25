package handler

import (
	"context"
	crand "crypto/rand"
	"crypto/subtle"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// 코노 방의 API와 화면. 방의 규칙은 room.go.

const (
	roomCookie         = "room_key"
	roomCodeChars      = "23456789ABCDEFGHJKMNPQRSTUVWXYZ" // 0·O·1·I·L은 헷갈려서 뺐다
	roomQueryMax       = 50
	roomsPerDay        = 10
	roomActsPer10s     = 30  // 한 사람당
	roomFindsPerMinute = 120 // 한 사람당
	roomMissPerMinute  = 30  // IP당 없는 코드. 코드 찍기를 막는다
	roomListDays       = 7   // 끝난 방의 목록을 보이는 날
	roomKeepDays       = 60  // 이름이 개인정보라 이만큼 지나면 지운다

	roomNoneText = "없는 방이에요"
	roomOverText = "끝난 방이에요"
)

var (
	roomKeyRe  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	roomSlotRe = regexp.MustCompile(`\{\w+\}`)
	roomCodeRe = regexp.MustCompile(`^[2-9A-HJKMNP-Z]{6}$`)
)

func newRoomCode() string {
	b := make([]byte, 6)
	for i := range b {
		n, _ := crand.Int(crand.Reader, big.NewInt(int64(len(roomCodeChars)))) // never errors since Go 1.24
		b[i] = roomCodeChars[n.Int64()]
	}
	return string(b)
}

func newRoomKey() string {
	b := make([]byte, 16)
	_, _ = crand.Read(b) // never errors since Go 1.24
	return hex.EncodeToString(b)
}

type roomRow struct {
	id       int64
	code     string
	hostKey  string
	state    roomState
	version  int
	openedAt time.Time
	closesAt time.Time
}

func (r *roomRow) closed(now time.Time) bool { return !now.Before(r.closesAt) }

// seen is the version the page sends back; closing by the clock changes it too.
func (r *roomRow) seen(now time.Time) string {
	if r.closed(now) {
		return fmt.Sprintf("%dc", r.version)
	}
	return fmt.Sprint(r.version)
}

// loadRoom returns nil for an unknown code and for a room that ended more than a week ago.
func loadRoom(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, code string, now time.Time, lock string) (*roomRow, error) {
	code = strings.ToUpper(code)
	if !roomCodeRe.MatchString(code) {
		return nil, nil
	}
	r, raw := &roomRow{code: code}, []byte{}
	err := q.QueryRowContext(ctx, `select room_id, host_key, state, version, created_at, closes_at from room where code = $1 and closes_at > $2 `+lock,
		code, now.AddDate(0, 0, -roomListDays)).Scan(&r.id, &r.hostKey, &raw, &r.version, &r.openedAt, &r.closesAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &r.state)
	}
	return r, err
}

// changeRoom locks the room, applies fn and saves. When fn refuses, nothing is saved.
func changeRoom(ctx context.Context, db *sql.DB, code string, now time.Time, fn func(*roomRow) error) (*roomRow, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	r, err := loadRoom(ctx, tx, code, now, "for update")
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, roomError(roomNoneText)
	}
	if r.closed(now) {
		return nil, roomError(roomOverText)
	}
	r.state.settle(now)
	if err := fn(r); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(r.state)
	if err != nil {
		return nil, err
	}
	r.version++
	if _, err := tx.ExecContext(ctx, `update room set state = $2, version = $3, closes_at = $4 where room_id = $1`, r.id, raw, r.version, r.closesAt); err != nil {
		return nil, err
	}
	return r, tx.Commit()
}

// ---- 앱용: 로그인 토큰(게스트 포함)

// RoomOpen opens a room, or returns the one I already have open.
func RoomOpen(db *sql.DB, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body struct {
			Name string `json:"name"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid body", nil)
			return
		}
		name, ok := cleanName(body.Name)
		if !ok || name == "" {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - name must be 1 to 8 characters", nil)
			return
		}
		code, key, err := openRoom(c.Request.Context(), db, c.GetInt64("memberId"), name, now())
		if err != nil {
			keepListFail(c, err)
			return
		}
		if code == "" {
			pkg.BaseResponse(c, http.StatusTooManyRequests, "error - too many rooms today", nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"code": code, "hostKey": key})
	}
}

// openRoom returns an empty code when the member opened too many rooms in the last 24 hours.
func openRoom(ctx context.Context, db *sql.DB, me int64, name string, now time.Time) (code, key string, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	// 빠르게 두 번 눌러도 방이 하나만 생기게 회원 행을 잠근다
	var one int
	if err := tx.QueryRowContext(ctx, `select 1 from member where member_id = $1 for update`, me).Scan(&one); err != nil {
		return "", "", err
	}
	err = tx.QueryRowContext(ctx, `select code, host_key from room where host_member_id = $1 and closes_at > $2 order by room_id desc limit 1`, me, now).Scan(&code, &key)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return code, key, err
	}
	if _, err := tx.ExecContext(ctx, `delete from room where created_at < $1`, now.AddDate(0, 0, -roomKeepDays)); err != nil {
		return "", "", err
	}
	var today int
	if err := tx.QueryRowContext(ctx, `select count(*) from room where host_member_id = $1 and created_at > $2`, me, now.Add(-24*time.Hour)).Scan(&today); err != nil {
		return "", "", err
	}
	if today >= roomsPerDay {
		return "", "", nil
	}
	state, err := json.Marshal(newRoomState(name))
	if err != nil {
		return "", "", err
	}
	code, key = newRoomCode(), newRoomKey()
	// 코드가 겹칠 확률은 8억 분의 1쯤이다. 겹치면 오류로 끝나고 다시 누르면 된다.
	if _, err := tx.ExecContext(ctx, `insert into room (code, host_member_id, host_key, state, created_at, closes_at) values ($1, $2, $3, $4, $5, $6)`,
		code, me, key, state, now, roomClosesAt(now)); err != nil {
		return "", "", err
	}
	return code, key, tx.Commit()
}

// RoomMine returns my open room, or null.
func RoomMine(db *sql.DB, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		var code, key string
		err := db.QueryRowContext(c.Request.Context(), `select code, host_key from room where host_member_id = $1 and closes_at > $2 order by room_id desc limit 1`,
			c.GetInt64("memberId"), now()).Scan(&code, &key)
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusOK, "success", nil)
			return
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"code": code, "hostKey": key})
	}
}

// ---- 웹용: 로그인 없음. 쿠키가 그 방의 자리를 가리킨다

func roomKeyOf(c *gin.Context) string {
	if v, err := c.Cookie(roomCookie); err == nil && roomKeyRe.MatchString(v) {
		return v
	}
	return ""
}

// setRoomCookie gives this browser the key of its seat-to-be.
func setRoomCookie(c *gin.Context, key string) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(roomCookie, key, roomKeepDays*24*3600, "/api/room", "", true, true)
}

// soon gives up on a Redis that does not answer: a room must not stop for it. f must not touch the gin context.
func soon[T any](f func() T) T {
	done := make(chan T, 1)
	go func() { done <- f() }()
	select {
	case v := <-done:
		return v
	case <-time.After(300 * time.Millisecond):
		log.Print("room redis: no answer")
		var zero T
		return zero
	}
}

// roomCount counts one event; when Redis is down nothing is limited, so an open room keeps working.
func roomCount(c *gin.Context, rdb *redis.Client, key string, ttl time.Duration) int64 {
	ctx := c.Request.Context()
	return soon(func() int64 {
		n, _ := kakaoCount(ctx, rdb, key, ttl)
		return n
	})
}

func roomMissKey(c *gin.Context, now time.Time) string {
	return "room:miss:" + clientIP(c) + ":" + now.UTC().Format("200601021504")
}

// guessing reports whether this IP tried too many unknown codes this minute.
func guessing(c *gin.Context, rdb *redis.Client, now time.Time) bool {
	ctx, key := c.Request.Context(), roomMissKey(c, now)
	return soon(func() int {
		n, _ := rdb.Get(ctx, key).Int()
		return n
	}) >= roomMissPerMinute
}

// roomForWeb loads the room and my id in it, or writes the refusal and returns nil.
// me is 0 for someone without a seat, which is allowed only when looking at a room that is over.
func roomForWeb(c *gin.Context, db *sql.DB, rdb *redis.Client, now time.Time) (*roomRow, int) {
	r, err := loadRoom(c.Request.Context(), db, c.Param("code"), now, "")
	if err != nil {
		webFail(c, err)
		return nil, 0
	}
	// 자리가 있으면 같은 와이파이의 누가 코드를 찍어 봐도 막지 않는다
	if !r.seated(c) && guessing(c, rdb, now) {
		pkg.BaseResponse(c, http.StatusTooManyRequests, webRetryText, nil)
		return nil, 0
	}
	if r == nil {
		roomCount(c, rdb, roomMissKey(c, now), 2*time.Minute)
		pkg.BaseResponse(c, http.StatusNotFound, roomNoneText, nil)
		return nil, 0
	}
	p := r.state.person(roomKeyOf(c))
	if r.closed(now) {
		if p == nil || p.Out {
			return r, 0
		}
		return r, p.ID
	}
	if p == nil {
		pkg.BaseResponse(c, http.StatusUnauthorized, "이름을 넣고 들어와 주세요", nil)
		return nil, 0
	}
	if p.Out {
		pkg.BaseResponse(c, http.StatusForbidden, "이 방에는 들어갈 수 없어요", nil)
		return nil, 0
	}
	return r, p.ID
}

func (r *roomRow) seated(c *gin.Context) bool {
	return r != nil && r.state.person(roomKeyOf(c)) != nil
}

func writeRoom(c *gin.Context, db *sql.DB, r *roomRow, me int, now time.Time) {
	ids := make([]int64, len(r.state.Songs))
	for i, s := range r.state.Songs {
		ids[i] = s.SongID
	}
	names := roomNames(c, db, ids)
	for i := range r.state.Songs { // 저장한 뒤라 보이는 이름만 바뀐다
		s := &r.state.Songs[i]
		s.Name, s.Singer = names(s.SongID, s.Name, s.Singer)
	}
	v := r.state.view(me, r.closed(now))
	v["v"] = r.seen(now)
	pkg.BaseResponse(c, http.StatusOK, "success", v)
}

// roomNames gives a song's names for the page's language: "Spring Day", "BTS · 봄날 (bomnal)".
// When they cannot be read the room still opens, with the names the machine shows.
func roomNames(c *gin.Context, db *sql.DB, ids []int64) func(id int64, name, singer string) (string, string) {
	var found map[int64]ForeignName
	if appLang(c.Query("lang")) != "" && len(ids) > 0 {
		var err error
		if found, err = foreignNames(c.Request.Context(), db, ids); err != nil {
			webReport(c, err)
		}
	}
	return func(id int64, name, singer string) (string, string) {
		f, ok := found[id]
		if !ok {
			return name, singer
		}
		title, sub := singTitle(name, f.NameEn, f.NameRoman)
		if f.ArtistEn != "" {
			singer = f.ArtistEn
		}
		if sub != "" {
			singer += " · " + sub
		}
		return title, singer
	}
}

// roomRefuse writes a refusal as text the page shows; anything else is our error.
func roomRefuse(c *gin.Context, err error) {
	var no roomError
	if !errors.As(err, &no) {
		webFail(c, err)
		return
	}
	status := http.StatusConflict
	if no == roomNoneText {
		status = http.StatusNotFound
	}
	pkg.BaseResponse(c, status, string(no), nil)
}

// RoomStateGet is what every page asks for again and again: 204 while nothing changed.
func RoomStateGet(db *sql.DB, rdb *redis.Client, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		at := now()
		r, me := roomForWeb(c, db, rdb, at)
		if r == nil {
			return
		}
		if !r.closed(at) && r.state.due(at) {
			var err error
			if r, err = changeRoom(c.Request.Context(), db, r.code, at, func(*roomRow) error { return nil }); err != nil {
				roomRefuse(c, err)
				return
			}
		}
		c.Header("Cache-Control", "no-store")
		if c.Query("v") == r.seen(at) {
			c.Status(http.StatusNoContent)
			return
		}
		writeRoom(c, db, r, me, at)
	}
}

// RoomJoin gives this browser a seat. The right hostKey takes the host's seat, from any browser.
func RoomJoin(db *sql.DB, rdb *redis.Client, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body struct {
			Name    string `json:"name"`
			HostKey string `json:"hostKey"`
		}
		if !webBody(c, &body) {
			return
		}
		name, ok := cleanName(body.Name)
		if !ok {
			pkg.BaseResponse(c, http.StatusBadRequest, "이름은 8자까지예요", nil)
			return
		}
		at := now()
		if guessing(c, rdb, at) {
			pkg.BaseResponse(c, http.StatusTooManyRequests, webRetryText, nil)
			return
		}
		key, fresh := roomKeyOf(c), false
		if key == "" {
			key, fresh = newRoomKey(), true
		}
		me := 0
		r, err := changeRoom(c.Request.Context(), db, c.Param("code"), at, func(r *roomRow) error {
			host := body.HostKey != ""
			if host && subtle.ConstantTimeCompare([]byte(body.HostKey), []byte(r.hostKey)) != 1 {
				return roomError("이 방에는 들어갈 수 없어요")
			}
			var err error
			me, err = r.state.join(key, name, host)
			return err
		})
		switch {
		case err == roomError(roomNoneText):
			roomCount(c, rdb, roomMissKey(c, at), 2*time.Minute)
			roomRefuse(c, err)
			return
		case err == roomError("이 방에는 들어갈 수 없어요"):
			pkg.BaseResponse(c, http.StatusForbidden, err.Error(), nil)
			return
		case err != nil:
			roomRefuse(c, err)
			return
		}
		if fresh {
			setRoomCookie(c, key)
		}
		writeRoom(c, db, r, me, at)
	}
}

// RoomAct applies one action (see roomState.act) and answers with the room as it is now.
func RoomAct(db *sql.DB, rdb *redis.Client, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		var act roomAct
		if !webBody(c, &act) {
			return
		}
		at, ctx := now(), c.Request.Context()
		r, me := roomForWeb(c, db, rdb, at)
		if r == nil {
			return
		}
		if roomCount(c, rdb, fmt.Sprintf("room:act:%s:%d", roomKeyOf(c), at.Unix()/10), 20*time.Second) > roomActsPer10s {
			pkg.BaseResponse(c, http.StatusTooManyRequests, "천천히 눌러 주세요", nil)
			return
		}
		var song *roomSong
		if act.Type == "add" {
			song = &roomSong{SongID: act.SongID}
			err := db.QueryRowContext(ctx, `select song_number, song_name, artist_name from song_info where song_info_id = $1 and deleted_at is null`,
				act.SongID).Scan(&song.Number, &song.Name, &song.Singer)
			if errors.Is(err, sql.ErrNoRows) {
				pkg.BaseResponse(c, http.StatusBadRequest, "없는 노래예요", nil)
				return
			}
			if err != nil {
				webFail(c, err)
				return
			}
		}
		r, err := changeRoom(ctx, db, r.code, at, func(r *roomRow) error {
			// 잠그기 전에 자리를 읽었다. 그 사이 내보내졌거나 자리를 넘겼을 수 있다
			if p := r.state.person(roomKeyOf(c)); p == nil || p.Out || p.ID != me {
				return roomError("이 방에는 들어갈 수 없어요")
			}
			if act.Type == "end" {
				if me != roomHostID {
					return roomError("방 연 사람만 할 수 있어요")
				}
				r.closesAt = at
				return nil
			}
			return r.state.act(me, act, song, at)
		})
		if err != nil {
			roomRefuse(c, err)
			return
		}
		writeRoom(c, db, r, me, at)
	}
}

// RoomSongs searches songs, or lists popular ones for an empty q.
// It is a POST because the gateway logs the full URL, and what a friend searches for must not end up there.
func RoomSongs(db *sql.DB, rdb *redis.Client, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body struct {
			Q string `json:"q"`
		}
		if !webBody(c, &body) {
			return
		}
		q := strings.TrimSpace(strings.ReplaceAll(body.Q, "\x00", "")) // Postgres rejects NUL
		if utf8.RuneCountInString(q) > roomQueryMax {
			pkg.BaseResponse(c, http.StatusBadRequest, "검색어가 너무 길어요", nil)
			return
		}
		at := now()
		r, _ := roomForWeb(c, db, rdb, at)
		if r == nil {
			return
		}
		if r.closed(at) {
			roomRefuse(c, roomError(roomOverText))
			return
		}
		if roomCount(c, rdb, "room:find:"+roomKeyOf(c)+":"+at.UTC().Format("200601021504"), 2*time.Minute) > roomFindsPerMinute {
			pkg.BaseResponse(c, http.StatusTooManyRequests, webRetryText, nil)
			return
		}
		var songs []webSong
		var err error
		if q == "" {
			songs, err = popularWebSongs(c.Request.Context(), db, rdb, at.In(konoKST))
		} else {
			songs, err = findWebSongs(c.Request.Context(), db, q)
		}
		if err != nil {
			webFail(c, err)
			return
		}
		ids := make([]int64, len(songs))
		for i, s := range songs {
			ids[i] = s.SongID
		}
		names := roomNames(c, db, ids)
		for i := range songs {
			songs[i].SongName, songs[i].SingerName = names(songs[i].SongID, songs[i].SongName, songs[i].SingerName)
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songs": songs})
	}
}

var (
	//go:embed web/room.html
	roomHTML string
	//go:embed web/qrcode.js
	qrcodeJS string

	//go:embed web/room_text.json
	roomTextJSON []byte

	roomText = loadPageText(roomTextJSON) // 열쇠가 한국어라 한국어는 없다
	roomPage = template.Must(template.New("room").Parse(roomHTML))
)

// RoomPage is the one page everyone uses, in a browser or inside the app.
func RoomPage(db *sql.DB, rdb *redis.Client, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		at, lang := now(), pageLang(c, append([]string{"ko"}, singLangs...), "ko")
		if lang == "ko" {
			lang = ""
		}
		say := func(ko string, name ...string) string {
			if text := roomText[lang][ko]; text != "" {
				ko = text
			}
			if len(name) > 0 {
				ko = roomSlotRe.ReplaceAllLiteralString(ko, name[0])
			}
			return ko
		}
		r, err := loadRoom(c.Request.Context(), db, c.Param("code"), at, "")
		if err != nil {
			webReport(c, err)
			c.String(http.StatusInternalServerError, say(webRetryText))
			return
		}
		if !r.seated(c) && guessing(c, rdb, at) {
			c.String(http.StatusTooManyRequests, say(webRetryText))
			return
		}
		status, data := http.StatusOK, gin.H{"Found": r != nil, "QR": template.JS(qrcodeJS), "Lang": lang, "Words": roomText[lang], "T": say}
		if r == nil {
			roomCount(c, rdb, roomMissKey(c, at), 2*time.Minute)
			status = http.StatusNotFound
		} else {
			data["Host"], data["Code"] = r.state.People[0].Name, r.code
			data["Date"] = r.openedAt.In(konoKST).Format("2006년 1월 2일")
			if lang != "" {
				data["Date"] = r.openedAt.In(konoKST).Format(time.DateOnly) // 화면이 그 언어로 바꾼다
			}
			if roomKeyOf(c) == "" {
				setRoomCookie(c, newRoomKey()) // 미리 준다: 들어가기 응답이 끊겨 다시 눌러도 같은 사람이다
			}
		}
		c.Header("Cache-Control", "no-store")
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.Status(status)
		if err := roomPage.Execute(c.Writer, data); err != nil {
			log.Printf("room page: %v", err)
		}
	}
}

// RoomStore counts a tap on the app button and sends the visitor to their store.
func RoomStore(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if code := strings.ToUpper(c.Param("code")); roomCodeRe.MatchString(code) {
			if _, err := db.ExecContext(c.Request.Context(), `update room set store_click_count = store_click_count + 1 where code = $1`, code); err != nil {
				log.Printf("room store count: %v", err)
			}
		}
		c.Redirect(http.StatusFound, storeURL(c.Request.UserAgent()))
	}
}

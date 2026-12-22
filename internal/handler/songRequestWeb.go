package handler

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"

	firebase "firebase.google.com/go/v4"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// 신청곡 링크의 웹용 API. 로그인이 없다: message는 화면에 그대로 보이는 글이고, 내부 오류 글은 내보내지 않는다.

const (
	requestSenderCookie   = "rq_sender"
	requestBodyMax        = 4 << 10
	requestQueryMax       = 50
	requestSongsMax       = 20
	requestSendsPerMinute = 10 // IP당. 코노 와이파이는 여럿이 IP 하나를 쓴다
	requestFindsPerMinute = 60
	requestsPerDay        = 5  // 한 사람이 한 링크에
	requestIPSendsPerDay  = 50 // IP 하나가 한 링크에. 쿠키를 버리면 위 제한을 피할 수 있어서 둔다
	requestsOpenMax       = 200
	requestPushEvery      = 10 * time.Minute

	requestClosedText = "지금은 신청을 받지 않아요"
	requestRetryText  = "잠시 후 다시 시도해 주세요"
)

var (
	senderKeyRe   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	requestCodeRe = regexp.MustCompile(`^[0-9A-Za-z]{8}$`)
)

// webReport skips cancelled requests: a friend closing the page mid-search is not an error.
func webReport(c *gin.Context, err error) {
	if c.Request.Context().Err() == nil {
		pkg.SendToSentryWithStack(c, err)
	}
}

func webFail(c *gin.Context, err error) {
	webReport(c, err)
	pkg.BaseResponse(c, http.StatusInternalServerError, requestRetryText, nil)
}

// webBody reads a small JSON body, or writes a 400 and returns false.
func webBody(c *gin.Context, dst any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, requestBodyMax)
	if err := c.ShouldBindJSON(dst); err != nil {
		pkg.BaseResponse(c, http.StatusBadRequest, "잘못된 요청이에요", nil)
		return false
	}
	return true
}

// requestSender returns the friend's anonymous key, issuing a new cookie when it is missing or malformed.
func requestSender(c *gin.Context) string {
	if v, err := c.Cookie(requestSenderCookie); err == nil && senderKeyRe.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never errors since Go 1.24
	key := hex.EncodeToString(b)
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(requestSenderCookie, key, 365*24*3600, "/api/r", "", true, true)
	return key
}

// openRequestLink finds the owner of an open link; ok is false for an unknown, replaced or closed one.
func openRequestLink(ctx context.Context, db *sql.DB, code string) (memberID int64, displayName string, ok bool, err error) {
	if !requestCodeRe.MatchString(code) {
		return 0, "", false, nil
	}
	err = db.QueryRowContext(ctx, `select member_id, display_name from song_request_link where code = $1 and is_open`, code).Scan(&memberID, &displayName)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	return memberID, displayName, err == nil, err
}

type webSong struct {
	SongID     int64  `json:"songId"`
	SongName   string `json:"songName"`
	SingerName string `json:"singerName"`
}

// uniqueWebSongs keeps the first of each same song (MR·live rows look identical on the page), up to requestSongsMax.
func uniqueWebSongs(songs []webSong) []webSong {
	seen, out := map[string]bool{}, []webSong{}
	for _, s := range songs {
		k := airec.DedupeKey(s.SongName, s.SingerName)
		if seen[k] {
			continue
		}
		seen[k] = true
		if out = append(out, s); len(out) == requestSongsMax {
			break
		}
	}
	return out
}

func findWebSongs(ctx context.Context, db *sql.DB, q string) ([]webSong, error) {
	byName, err := searchSongsByName(ctx, db, q, requestSongsMax, 0)
	if err != nil {
		return nil, err
	}
	byArtist, err := searchSongsByArtist(ctx, db, q, requestSongsMax, 0)
	if err != nil {
		return nil, err
	}
	half := min(len(byName), requestSongsMax/2)
	songs := []webSong{}
	for _, list := range []models.SongInfoSlice{byName[:half], byArtist, byName[half:]} {
		for _, s := range list {
			if !s.DeletedAt.Valid {
				songs = append(songs, webSong{s.SongInfoID, s.SongName, s.ArtistName})
			}
		}
	}
	return uniqueWebSongs(songs), nil
}

// popularWebSongs is this hour's chart, or the most-liked songs when the chart is missing or Redis is down.
func popularWebSongs(ctx context.Context, db *sql.DB, rdb *redis.Client, now time.Time) ([]webSong, error) {
	base, err := chartKeyBase(now)
	if err != nil {
		return nil, err
	}
	songs := []webSong{}
	raw, err := rdb.Get(ctx, base+"_MIXED_ALL").Bytes()
	if err == nil {
		var chart []V2RedisChartResponse
		if err = json.Unmarshal(raw, &chart); err == nil {
			for _, s := range chart {
				songs = append(songs, webSong{int64(s.SongInfoId), s.SongName, s.ArtistName})
			}
		}
	}
	if err != nil && !errors.Is(err, redis.Nil) {
		log.Printf("song request chart: %v", err)
	}
	if len(songs) > 0 {
		return uniqueWebSongs(songs), nil
	}
	rows, err := db.QueryContext(ctx, `select song_info_id, song_name, artist_name from song_info where deleted_at is null
		order by melon_likes desc nulls last, song_info_id limit $1`, requestSongsMax*2)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s webSong
		if err := rows.Scan(&s.SongID, &s.SongName, &s.SingerName); err != nil {
			return nil, err
		}
		songs = append(songs, s)
	}
	return uniqueWebSongs(songs), rows.Err()
}

// SongRequestSongs searches songs, or lists popular ones for an empty q (which also counts one page view).
// It is a POST because the gateway logs the full URL, and what a friend searches for must not end up there.
func SongRequestSongs(db *sql.DB, rdb *redis.Client, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body struct {
			Q string `json:"q"`
		}
		if !webBody(c, &body) {
			return
		}
		q := strings.TrimSpace(strings.ReplaceAll(body.Q, "\x00", "")) // Postgres rejects NUL
		if utf8.RuneCountInString(q) > requestQueryMax {
			pkg.BaseResponse(c, http.StatusBadRequest, "검색어가 너무 길어요", nil)
			return
		}
		ctx := c.Request.Context()
		owner, _, ok, err := openRequestLink(ctx, db, c.Param("code"))
		if err != nil {
			webFail(c, err)
			return
		}
		if !ok {
			pkg.BaseResponse(c, http.StatusNotFound, requestClosedText, nil)
			return
		}
		at := now().In(konoKST)
		// Redis가 안 되면 검색은 막지 않는다
		if n, ok := kakaoCount(ctx, rdb, "songreq:find:"+clientIP(c)+":"+at.Format("200601021504"), 2*time.Minute); ok && n > requestFindsPerMinute {
			pkg.BaseResponse(c, http.StatusTooManyRequests, requestRetryText, nil)
			return
		}
		var songs []webSong
		if q == "" {
			if _, err := db.ExecContext(ctx, `update song_request_link set view_count = view_count + 1 where member_id = $1`, owner); err != nil {
				log.Printf("song request view count: %v", err)
			}
			songs, err = popularWebSongs(ctx, db, rdb, at)
		} else {
			songs, err = findWebSongs(ctx, db, q)
		}
		if err != nil {
			webFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songs": songs})
	}
}

// SongRequestSend stores one friend's request. A blocked friend passes the same checks and sees the same answer, but nothing is stored.
func SongRequestSend(db *sql.DB, rdb *redis.Client, now func() time.Time, push func(memberID int64, body string)) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body struct {
			SongID   int64  `json:"songId"`
			Nickname string `json:"nickname"`
		}
		if !webBody(c, &body) {
			return
		}
		nickname, ok := cleanName(body.Nickname)
		if !ok {
			pkg.BaseResponse(c, http.StatusBadRequest, "별명은 8자까지예요", nil)
			return
		}
		if nickname == "" {
			nickname = "익명"
		}
		ctx := c.Request.Context()
		owner, _, ok, err := openRequestLink(ctx, db, c.Param("code"))
		if err != nil {
			webFail(c, err)
			return
		}
		if !ok {
			pkg.BaseResponse(c, http.StatusNotFound, requestClosedText, nil)
			return
		}
		var song, artist string
		err = db.QueryRowContext(ctx, `select song_name, artist_name from song_info where song_info_id = $1 and deleted_at is null`, body.SongID).Scan(&song, &artist)
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusBadRequest, "없는 노래예요", nil)
			return
		}
		if err != nil {
			webFail(c, err)
			return
		}

		sender, at, ip := requestSender(c), now().In(konoKST), clientIP(c)
		day := at.Format("20060102")
		ipN, ok := kakaoCount(ctx, rdb, "songreq:send:"+ip+":"+at.Format("200601021504"), 2*time.Minute)
		if ok && ipN > requestSendsPerMinute {
			pkg.BaseResponse(c, http.StatusTooManyRequests, "잠시 후 다시 보내 주세요", nil)
			return
		}
		var ipDayN int64
		if ok {
			ipDayN, ok = kakaoCount(ctx, rdb, fmt.Sprintf("songreq:ipday:%d:%s:%s", owner, ip, day), 48*time.Hour)
		}
		if !ok { // 셀 수 없으면 받지 않는다
			pkg.BaseResponse(c, http.StatusServiceUnavailable, requestRetryText, nil)
			return
		}
		if ipDayN > requestIPSendsPerDay {
			pkg.BaseResponse(c, http.StatusTooManyRequests, "오늘은 더 보낼 수 없어요", nil)
			return
		}

		var open int
		var blocked, again bool
		if err := db.QueryRowContext(ctx, `select
			(select count(*) from song_request where member_id = $1 and done_at is null and created_at > now() - interval '30 days'),
			exists (select 1 from song_request_block where member_id = $1 and sender_key = $2),
			exists (select 1 from song_request where member_id = $1 and sender_key = $2 and song_info_id = $3 and done_at is null)`,
			owner, sender, body.SongID).Scan(&open, &blocked, &again); err != nil {
			webFail(c, err)
			return
		}
		// 응답을 못 받아 같은 곡을 다시 보낸 것은 세지 않는다. 막힌 사람은 똑같이 세어야 막힌 줄 모른다.
		if !again {
			if open >= requestsOpenMax {
				pkg.BaseResponse(c, http.StatusConflict, "신청곡이 꽉 찼어요", nil)
				return
			}
			dayN, ok := kakaoCount(ctx, rdb, fmt.Sprintf("songreq:day:%d:%s:%s", owner, sender, day), 48*time.Hour)
			if !ok {
				pkg.BaseResponse(c, http.StatusServiceUnavailable, requestRetryText, nil)
				return
			}
			if dayN > requestsPerDay {
				pkg.BaseResponse(c, http.StatusTooManyRequests, "오늘은 5곡까지 보낼 수 있어요", nil)
				return
			}
		}
		if !blocked {
			var isNew bool // xmax = 0: 고친 줄이 아니라 새 줄
			if err := db.QueryRowContext(ctx, `insert into song_request (member_id, song_info_id, nickname, sender_key) values ($1, $2, $3, $4)
				on conflict (member_id, song_info_id, sender_key) where done_at is null
				do update set nickname = excluded.nickname, created_at = now()
				returning (xmax = 0)`, owner, body.SongID, nickname, sender).Scan(&isNew); err != nil {
				webFail(c, err)
				return
			}
			if isNew {
				first, err := rdb.SetNX(ctx, fmt.Sprintf("songreq:push:%d", owner), 1, requestPushEvery).Result()
				if err != nil {
					log.Printf("song request push limit: %v", err)
				} else if first {
					push(owner, song+" – "+artist)
				}
			}
		}
		pkg.BaseResponse(c, http.StatusOK, "보냈어요", nil)
	}
}

// PushSongRequest tells the owner about a new request in the background. The nickname stays out: it would show on the lock screen.
func PushSongRequest(db *sql.DB, app *firebase.App) func(int64, string) {
	return func(memberID int64, body string) {
		go SendNotification(db, app, NotificationMessage{
			Title:             "새 신청곡이 왔어요",
			Body:              body,
			ReceiverMemberIds: []int64{memberID},
			ScreenType:        RequestScreen,
		})
	}
}

//go:embed web/song_request.html
var songRequestHTML string

var songRequestPage = template.Must(template.New("song_request").Parse(songRequestHTML))

// SongRequestPage is the page a friend opens. An unknown, replaced or closed link gets the same "not taking requests" page.
func SongRequestPage(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		code := c.Param("code")
		_, name, ok, err := openRequestLink(c.Request.Context(), db, code)
		if err != nil {
			webReport(c, err)
			c.String(http.StatusInternalServerError, requestRetryText)
			return
		}
		status := http.StatusNotFound
		if ok {
			status = http.StatusOK
			requestSender(c)
		}
		c.Header("Cache-Control", "no-store")
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.Status(status)
		if err := songRequestPage.Execute(c.Writer, gin.H{"Open": ok, "Name": name, "Code": code}); err != nil {
			log.Printf("song request page: %v", err)
		}
	}
}

// SongRequestStore counts a "나도 신청받기" tap and sends the friend to their store.
func SongRequestStore(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if code := c.Param("code"); requestCodeRe.MatchString(code) {
			if _, err := db.ExecContext(c.Request.Context(), `update song_request_link set store_click_count = store_click_count + 1 where code = $1`, code); err != nil {
				log.Printf("song request store count: %v", err)
			}
		}
		to, ua := "https://linktr.ee/singsong7", c.Request.UserAgent()
		if strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPad") {
			to = "https://apps.apple.com/app/id6847138552"
		} else if strings.Contains(ua, "Android") {
			to = "https://play.google.com/store/apps/details?id=com.singsongsangsong_frontend"
		}
		c.Redirect(http.StatusFound, to)
	}
}

package handler

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
)

// 신청곡 링크의 앱용 API. 친구가 쓰는 웹용은 songRequestWeb.go.

const (
	songRequestBase    = "https://singsong.sunzip.org/api/r/"
	songRequestNameMax = 8
	requestCodeChars   = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

type songRequestLink struct {
	URL         string `json:"url"`
	DisplayName string `json:"displayName"`
	IsOpen      bool   `json:"isOpen"`
}

// scanRequestLink reads "code, display_name, is_open".
func scanRequestLink(row *sql.Row) (songRequestLink, error) {
	var l songRequestLink
	var code string
	err := row.Scan(&code, &l.DisplayName, &l.IsOpen)
	l.URL = songRequestBase + code
	return l, err
}

// blankLetters look like nothing but are not spaces: Hangul fillers and the braille blank ("투명 닉네임").
const blankLetters = "\u3164\u115f\u1160\uffa0\u2800"

// cleanName drops control and invisible characters (keeping the emoji joiner), trims, and reports whether at most 8 characters are left.
func cleanName(s string) (string, bool) {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || (unicode.Is(unicode.Cf, r) && r != '\u200d') || strings.ContainsRune(blankLetters, r) {
			return -1
		}
		return r
	}, s))
	if strings.Trim(s, "\u200d") == "" {
		return "", true
	}
	if utf8.RuneCountInString(s) > songRequestNameMax {
		return "", false
	}
	return s, true
}

func newRequestCode() string {
	b := make([]byte, 8)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(requestCodeChars)))) // never errors since Go 1.24
		b[i] = requestCodeChars[n.Int64()]
	}
	return string(b)
}

// SongRequestLinkPut creates my link (displayName required) or changes its name or open state.
func SongRequestLinkPut(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body struct {
			DisplayName *string `json:"displayName"`
			IsOpen      *bool   `json:"isOpen"`
		}
		if err := c.ShouldBindJSON(&body); err != nil || (body.DisplayName == nil && body.IsOpen == nil) {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid body", nil)
			return
		}
		if rejectGuestID(c, db) {
			return
		}
		ctx, me := c.Request.Context(), c.GetInt64("memberId")
		var row *sql.Row
		if body.DisplayName != nil {
			name, ok := cleanName(*body.DisplayName)
			if !ok || name == "" {
				pkg.BaseResponse(c, http.StatusBadRequest, "error - name must be 1 to 8 characters", nil)
				return
			}
			row = db.QueryRowContext(ctx, `insert into song_request_link (member_id, code, display_name, is_open)
				values ($1, $2, $3, coalesce($4, true))
				on conflict (member_id) do update set display_name = excluded.display_name, is_open = coalesce($4, song_request_link.is_open)
				returning code, display_name, is_open`, me, newRequestCode(), name, body.IsOpen)
		} else {
			row = db.QueryRowContext(ctx, `update song_request_link set is_open = $2 where member_id = $1
				returning code, display_name, is_open`, me, *body.IsOpen)
		}
		link, err := scanRequestLink(row)
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - no link yet", nil)
			return
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", link)
	}
}

// SongRequestLinkRotate gives my link a new code; the old address stops working at once.
func SongRequestLinkRotate(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		link, err := scanRequestLink(db.QueryRowContext(c.Request.Context(), `update song_request_link set code = $2 where member_id = $1
			returning code, display_name, is_open`, c.GetInt64("memberId"), newRequestCode()))
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusNotFound, "error - no link", nil)
			return
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", link)
	}
}

type songRequestItem struct {
	RequestID int64     `json:"requestId"`
	Nickname  string    `json:"nickname"`
	CreatedAt time.Time `json:"createdAt"`
}

type requestedSong struct {
	SongID     int64             `json:"songId"`
	SongNumber int               `json:"songNumber"`
	SongName   string            `json:"songName"`
	SingerName string            `json:"singerName"`
	Album      string            `json:"album"`
	Requests   []songRequestItem `json:"requests"`
}

// openSongRequests groups the last 30 days' requests by song: most requesters first, then the latest.
func openSongRequests(ctx context.Context, db *sql.DB, memberID int64) ([]requestedSong, error) {
	rows, err := db.QueryContext(ctx, `select r.song_request_id, r.nickname, r.created_at, s.song_info_id, s.song_number, s.song_name, s.artist_name, coalesce(s.album, '')
		from song_request r join song_info s on s.song_info_id = r.song_info_id
		where r.member_id = $1 and r.done_at is null and r.created_at > now() - interval '30 days'
		order by r.created_at desc, r.song_request_id desc`, memberID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	songs, at := []requestedSong{}, map[int64]int{}
	for rows.Next() {
		var r songRequestItem
		var s requestedSong
		if err := rows.Scan(&r.RequestID, &r.Nickname, &r.CreatedAt, &s.SongID, &s.SongNumber, &s.SongName, &s.SingerName, &s.Album); err != nil {
			return nil, err
		}
		i, ok := at[s.SongID]
		if !ok {
			i = len(songs)
			at[s.SongID] = i
			songs = append(songs, s)
		}
		songs[i].Requests = append(songs[i].Requests, r)
	}
	slices.SortStableFunc(songs, func(a, b requestedSong) int { return len(b.Requests) - len(a.Requests) })
	return songs, rows.Err()
}

// SongRequestList returns my link (null before I make one) and the open requests.
func SongRequestList(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, me := c.Request.Context(), c.GetInt64("memberId")
		link, err := scanRequestLink(db.QueryRowContext(ctx, `select code, display_name, is_open from song_request_link where member_id = $1`, me))
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"link": nil, "songs": []requestedSong{}})
			return
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		songs, err := openSongRequests(ctx, db, me)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"link": link, "songs": songs})
	}
}

// SongRequestDone takes every open request for one song off my list (sung or deleted).
func SongRequestDone(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		songID, err := strconv.ParseInt(c.Param("songId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid songId", nil)
			return
		}
		if _, err := db.ExecContext(c.Request.Context(), `update song_request set done_at = now()
			where member_id = $1 and song_info_id = $2 and done_at is null`, c.GetInt64("memberId"), songID); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

// SongRequestReport reports one request, blocks the person who sent it, and takes everything they sent me off the list.
func SongRequestReport(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID, err := strconv.ParseInt(c.Param("requestId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid requestId", nil)
			return
		}
		ctx, me := c.Request.Context(), c.GetInt64("memberId")
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			keepListFail(c, err)
			return
		}
		defer tx.Rollback()
		var sender string
		err = tx.QueryRowContext(ctx, `update song_request set reported_at = coalesce(reported_at, now())
			where song_request_id = $1 and member_id = $2 returning sender_key`, requestID, me).Scan(&sender)
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusNotFound, "error - no request", nil)
			return
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `insert into song_request_block (member_id, sender_key) values ($1, $2) on conflict do nothing`, me, sender)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `update song_request set done_at = now() where member_id = $1 and sender_key = $2 and done_at is null`, me, sender)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

// SongRequestUnblock lets everyone I blocked send again.
func SongRequestUnblock(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, err := db.ExecContext(c.Request.Context(), `delete from song_request_block where member_id = $1`, c.GetInt64("memberId")); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

// SongRequestClear empties my list at once, for when someone floods the link.
func SongRequestClear(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, err := db.ExecContext(c.Request.Context(), `update song_request set done_at = now() where member_id = $1 and done_at is null`, c.GetInt64("memberId")); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

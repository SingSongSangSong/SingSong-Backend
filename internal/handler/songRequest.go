package handler

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"math/big"
	"net/http"
	"strings"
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

// cleanName drops control and invisible format characters (keeping the emoji joiner), trims, and reports whether at most 8 characters are left.
func cleanName(s string) (string, bool) {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || (unicode.Is(unicode.Cf, r) && r != '‍') {
			return -1
		}
		return r
	}, s))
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

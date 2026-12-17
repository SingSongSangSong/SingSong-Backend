package handler

import (
	"SingSong-Server/internal/game"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

const worldcupTop = 10

func worldcupMember(c *gin.Context) (int64, bool) {
	id, _ := c.Get("memberId")
	memberID, _ := id.(int64)
	if memberID <= 0 {
		pkg.BaseResponse(c, http.StatusUnauthorized, "unauthorized", nil)
		return 0, false
	}
	return memberID, true
}

// WorldcupThemes godoc
// @Summary 월드컵 주제 목록
// @Tags Worldcup
// @Produce json
// @Success 200 {object} pkg.BaseResponseStruct{data=[]game.Theme} "성공"
// @Router /v1/worldcup/themes [get]
// @Security BearerAuth
func WorldcupThemes(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := worldcupMember(c); !ok {
			return
		}
		themes, err := game.Themes(c.Request.Context(), db)
		if err != nil {
			quizFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", themes)
	}
}

type WorldcupStartResponse struct {
	PlayID  int64        `json:"playId"`
	Theme   string       `json:"theme"`
	Name    string       `json:"name"`
	Entries []game.Entry `json:"entries"`
}

// WorldcupStart godoc
// @Summary 월드컵 시작 (참가자 16명 뽑기)
// @Tags Worldcup
// @Produce json
// @Param theme path string true "주제 키"
// @Success 200 {object} pkg.BaseResponseStruct{data=WorldcupStartResponse} "성공"
// @Router /v1/worldcup/{theme}/start [post]
// @Security BearerAuth
func WorldcupStart(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID, ok := worldcupMember(c)
		if !ok {
			return
		}
		theme := c.Param("theme")
		ctx := c.Request.Context()
		// *rand.Rand is not goroutine-safe
		entries, err := game.DrawEntries(ctx, db, theme, rand.New(rand.NewSource(time.Now().UnixNano())))
		if errors.Is(err, game.ErrUnknownTheme) {
			pkg.BaseResponse(c, http.StatusNotFound, "unknown theme", nil)
			return
		}
		if errors.Is(err, game.ErrTooFew) {
			pkg.BaseResponse(c, http.StatusServiceUnavailable, "worldcup unavailable", nil)
			return
		}
		if err != nil {
			quizFail(c, err)
			return
		}
		b, err := json.Marshal(entries)
		if err != nil {
			quizFail(c, err)
			return
		}
		out := WorldcupStartResponse{Theme: theme, Entries: entries}
		out.Name, _ = game.ThemeName(theme)
		if err := db.QueryRowContext(ctx, `insert into worldcup_play (member_id, theme, entries) values ($1,$2,$3) returning worldcup_play_id`,
			memberID, theme, b).Scan(&out.PlayID); err != nil {
			quizFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}

type WorldcupFinishRequest struct {
	Winners []int `json:"winners"`
}

type WorldcupFinishResponse struct {
	Winner   game.Entry       `json:"winner"`
	WinRate  float64          `json:"winRate"`
	FirstWin bool             `json:"firstWin"`
	Top      []game.WinnerRow `json:"top"`
}

// WorldcupFinish godoc
// @Summary 월드컵 끝내기 (대진 확인 뒤 우승 기록)
// @Tags Worldcup
// @Accept json
// @Produce json
// @Param id path int true "판 id"
// @Param body body WorldcupFinishRequest true "winners: 판마다의 승자 번호 15개"
// @Success 200 {object} pkg.BaseResponseStruct{data=WorldcupFinishResponse} "성공"
// @Router /v1/worldcup/plays/{id}/finish [post]
// @Security BearerAuth
func WorldcupFinish(db *sql.DB, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID, ok := worldcupMember(c)
		if !ok {
			return
		}
		playID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "invalid play id", nil)
			return
		}
		var req WorldcupFinishRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "invalid winners", nil)
			return
		}
		ctx := c.Request.Context()
		var owner int64
		var theme string
		var raw []byte
		var finished sql.NullTime
		err = db.QueryRowContext(ctx, `select member_id, theme, entries, finished_at from worldcup_play where worldcup_play_id=$1`, playID).
			Scan(&owner, &theme, &raw, &finished)
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusNotFound, "play not found", nil)
			return
		}
		if err != nil {
			quizFail(c, err)
			return
		}
		if owner != memberID {
			pkg.BaseResponse(c, http.StatusForbidden, "not your play", nil)
			return
		}
		if finished.Valid {
			pkg.BaseResponse(c, http.StatusConflict, "already finished", nil)
			return
		}
		var entries []game.Entry
		if err := json.Unmarshal(raw, &entries); err != nil {
			quizFail(c, err)
			return
		}
		w, valid := game.WinnerOf(len(entries), req.Winners)
		if !valid {
			pkg.BaseResponse(c, http.StatusBadRequest, "invalid bracket", nil)
			return
		}
		winners, _ := json.Marshal(req.Winners)
		// 한 번만: 동시에 두 번 와도 먼저 끝낸 쪽만 적용된다.
		res, err := db.ExecContext(ctx, `update worldcup_play set winners=$2, winner_key=$3, finished_at=$4
			where worldcup_play_id=$1 and finished_at is null`, playID, winners, entries[w].Key, now())
		if err != nil {
			quizFail(c, err)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			pkg.BaseResponse(c, http.StatusConflict, "already finished", nil)
			return
		}
		out := WorldcupFinishResponse{Winner: entries[w]}
		if out.WinRate, _, err = game.WinStats(ctx, db, theme, entries[w].Key); err != nil {
			quizFail(c, err)
			return
		}
		// 첫 우승 = 이 테마에서 이 곡이 이전에 끝난 판(누구든)에서 우승한 적이 없다.
		var prior bool
		if err = db.QueryRowContext(ctx, `select exists (select 1 from worldcup_play where theme=$1 and winner_key=$2
			and finished_at is not null and worldcup_play_id <> $3)`, theme, entries[w].Key, playID).Scan(&prior); err != nil {
			quizFail(c, err)
			return
		}
		out.FirstWin = !prior
		if out.Top, err = game.TopWinners(ctx, db, theme, worldcupTop); err != nil {
			quizFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}

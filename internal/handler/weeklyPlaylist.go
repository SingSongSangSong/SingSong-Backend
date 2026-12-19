package handler

import (
	"SingSong-Server/internal/game"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// WeeklyPlaylists godoc
// @Summary 이번 주 플리 목록 (공개된 것, 최신순 최대 12개)
// @Tags Playlist
// @Produce json
// @Success 200 {object} pkg.BaseResponseStruct{data=[]game.PlaylistSummary} "성공"
// @Router /v1/playlists/weekly [get]
func WeeklyPlaylists(db *sql.DB, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		out, err := game.WeeklyPlaylists(c.Request.Context(), db, game.KSTDate(now()))
		if err != nil {
			quizFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}

// WeeklyPlaylist godoc
// @Summary 이번 주 플리 상세 (곡 목록)
// @Tags Playlist
// @Produce json
// @Param id path int true "플리 id"
// @Success 200 {object} pkg.BaseResponseStruct{data=game.PlaylistDetail} "성공"
// @Failure 404 {object} pkg.BaseResponseStruct "없음 또는 미공개"
// @Router /v1/playlists/weekly/{id} [get]
func WeeklyPlaylist(db *sql.DB, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusNotFound, "error - playlist not found", nil)
			return
		}
		out, err := game.WeeklyPlaylist(c.Request.Context(), db, id, game.KSTDate(now()))
		if errors.Is(err, game.ErrPlaylistNotFound) {
			pkg.BaseResponse(c, http.StatusNotFound, "error - playlist not found", nil)
			return
		}
		if err != nil {
			quizFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}

package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"github.com/gin-gonic/gin"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// Released apps ask for a failed page again at once, about 15 times a second; a slow failure keeps that off a struggling DB.
const relatedFailDelay = 2 * time.Second

type relatedSongResponse struct {
	Songs    []AiSongResponse `json:"songs"`
	NextPage int              `json:"nextPage"`
}

var (
	defaultSize     = "20"
	defaultPage     = "1"
	maximumSongSize = 100
)

// RelatedSong godoc
// @Summary      비슷한 노래들을 조회합니다
// @Description  곡과 비슷한 노래를 가까운 순으로 100곡까지 나눠 돌려줍니다. 더 없으면 빈 배열과 nextPage 1입니다. 내가 "몰라요"한 곡은 빠집니다. 비슷한 곡을 고를 근거가 없는 곡은 처음부터 빈 배열입니다.
// @Tags         Songs
// @Accept       json
// @Produce      json
// @Param        songId path string true "songId"
// @Param        page query int false "현재 조회할 노래 목록의 쪽수. 입력하지 않는다면 기본값인 1쪽을 조회"
// @Param        size query int false "한번에 조회할 노래 개수. 입력하지 않는다면 기본값인 20개씩 조회"
// @Success      200 {object} pkg.BaseResponseStruct{data=relatedSongResponse} "성공"
// @Router       /v1/songs/{songId}/related [get]
// @Router       /v2/songs/{songId}/related [get]
// @Security BearerAuth
func RelatedSong(db *sql.DB, deps airec.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		songID, err := strconv.ParseInt(c.Param("songId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid songId", nil)
			return
		}
		size, err := strconv.Atoi(c.DefaultQuery("size", defaultSize))
		if err != nil || size < 0 || size > maximumSongSize {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid size parameter", nil)
			return
		}
		page, err := strconv.Atoi(c.DefaultQuery("page", defaultPage))
		if err != nil || page < 0 {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid page parameter", nil)
			return
		}
		ctx, memberID := c.Request.Context(), c.GetInt64("memberId")
		res := relatedSongResponse{Songs: []AiSongResponse{}, NextPage: 1}
		ids, err := airec.SimilarToSong(ctx, deps, songID)
		var unknown []int64
		if err == nil {
			unknown, err = unknownSongIDs(ctx, db, memberID)
		}
		if err == nil {
			ids = slices.DeleteFunc(ids, func(id int64) bool { return slices.Contains(unknown, id) })
			from := min(min(max(page-1, 0), len(ids))*size, len(ids)) // inner min: a huge page must not overflow
			if ids = ids[from:min(from+size, len(ids))]; len(ids) > 0 {
				ranked := make([]airec.Scored, len(ids))
				for i, id := range ids {
					ranked[i].SongInfoID = id
				}
				res.NextPage = max(page, 1) + 1
				res.Songs, err = fillAiSongs(ctx, db, memberID, ranked)
			}
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			select {
			case <-ctx.Done():
			case <-time.After(relatedFailDelay):
			}
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "ok", res)
	}
}

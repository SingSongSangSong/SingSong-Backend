package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"net/http"
)

type refreshRequestV2 struct {
	Tag  string `json:"tag"`
	Page int    `json:"page"`
	Sort string `json:"sort"` // "popular" = 멜론 좋아요 순, 그 밖(없음 포함) = 추천순
	songFilter
}

type refreshResponseV2 struct {
	Song     []refreshResponse `json:"songs"`
	NextPage int               `json:"nextPage"`
}

// RefreshRecommendationV2 godoc
// @Summary      새로고침 노래 추천V2
// @Description  태그에 해당하는 노래 목록을 보여줍니다. 첫페이지는 1입니당!
// @Tags         Recommendation
// @Accept       json
// @Produce      json
// @Param        songs   body      refreshRequestV2  true  "태그"
// @Success      200 {object} pkg.BaseResponseStruct{data=refreshResponseV2} "성공"
// @Router       /v2/recommend/refresh [post]
// @Security BearerAuth
func RefreshRecommendationV2(db *sql.DB, rdb *redis.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}

		request := &refreshRequestV2{}
		if err := c.ShouldBindJSON(&request); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		column, err := MapTagToColumnV4(request.Tag)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid tag", nil)
			return
		}

		page := request.Page
		if page < 1 {
			page = 1 // 최소 1페이지부터 시작
		}
		if page == 1 { // 목록을 연 것만 센다. 아래로 넘기는 것은 아니다
			go saveLastTag(rdb, memberId.(int64), column) // 목록은 Redis를 기다리지 않는다
		}
		offset := (page - 1) * pageSize

		request.Popular = request.Sort == "popular"
		refreshSongs, err := querySongsByTag(c.Request.Context(), db, memberId.(int64), column, pageSize, offset, request.songFilter)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		pkg.BaseResponse(c, http.StatusOK, "success", refreshResponseV2{Song: refreshSongs, NextPage: page + 1})
	}
}

package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"net/http"
)

// GetRecommendationV2 godoc
// @Summary      AI가 골랐송 Without GRPC
// @Description  사용자의 프로필을 기반으로 추천된 노래를 반환합니다. 페이지당 20개의 노래를 반환합니다.
// @Tags         Recommendation
// @Accept       json
// @Produce      json
// @Param        pageId path int true "Page ID"
// @Success      200 {object} pkg.BaseResponseStruct{data=UserProfileResponse} "성공"
// @Router       /v2/recommend/recommendation/ai [get]
// @Router       /v2/recommend/recommendation/{pageId} [get]
// @Security BearerAuth
func GetRecommendationV2(db *sql.DB, redisClient *redis.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		// memberId 가져오기
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}

		// memberId를 int64로 변환
		if _, ok := memberId.(int64); !ok {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId found in context is invalid type"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - invalid memberId type", nil)
			return
		}

		// shortcut: 벡터 DB를 지워 늘 빈 추천, AI 추천을 Go로 다시 만들 때 채운다
		pkg.BaseResponse(c, http.StatusOK, "ok", UserProfileResponse{Songs: []SongResponse{}})
	}
}

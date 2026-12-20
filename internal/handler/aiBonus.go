package handler

import (
	"SingSong-Server/internal/pkg"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type AiBonusResponse struct {
	Granted   bool `json:"granted"`
	Remaining int  `json:"remaining"`
}

// AiBonus godoc
// @Summary      광고 시청 보너스 받기
// @Description  보상형 광고를 본 뒤 호출하면 AI 추천 3번을 더 줍니다. 하루 3번까지
// @Tags         Recommendation
// @Accept       json
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=AiBonusResponse} "성공"
// @Router       /v2/recommend/recommendation/ai-bonus [post]
// @Security BearerAuth
func AiBonus(rdb *redis.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, ok := c.Get("memberId")
		id, isInt := memberId.(int64)
		if !ok || !isInt {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}
		free := aiDailyFree()
		if free == 0 || rdb == nil {
			pkg.BaseResponse(c, http.StatusOK, "success", AiBonusResponse{Granted: true})
			return
		}
		granted, remaining, ok := aiBonusGrant(c.Request.Context(), rdb, id, time.Now(), free)
		if !ok {
			log.Printf("ai quota redis error (bonus)")
			pkg.SendToSentryWithStack(c, fmt.Errorf("ai quota redis error"))
			granted, remaining = true, 0 // fail open
		}
		pkg.BaseResponse(c, http.StatusOK, "success", AiBonusResponse{Granted: granted, Remaining: remaining})
	}
}

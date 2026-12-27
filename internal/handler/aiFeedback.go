package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

type AiFeedbackRequest struct {
	Good *bool `json:"good" binding:"required"`
}

// AiFeedback godoc
// @Summary      AI 답이 좋았는지 남기기
// @Description  AI 물어봐 답(logId)에 👍/👎를 남깁니다. 다시 보내면 바뀝니다. 내 답만 됩니다
// @Tags         Recommendation
// @Accept       json
// @Produce      json
// @Param        logId   path      int                true  "AI 답의 logId"
// @Param        input   body      AiFeedbackRequest  true  "좋았으면 true"
// @Success      200 {object} pkg.BaseResponseStruct "성공"
// @Router       /v2/recommend/recommendation/searchLog/{logId}/feedback [put]
// @Security BearerAuth
func AiFeedback(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, ok := c.Get("memberId")
		id, isInt := memberId.(int64)
		if !ok || !isInt {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}
		logID, err := strconv.ParseInt(c.Param("logId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid logId", nil)
			return
		}
		var req AiFeedbackRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}
		// member_id in the where: nobody rates someone else's answer
		res, err := db.ExecContext(c.Request.Context(), `update llm_search_log set good = $1 where llm_search_log_id = $2 and member_id = $3`, *req.Good, logID, id)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			pkg.BaseResponse(c, http.StatusNotFound, "error - no such answer", nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

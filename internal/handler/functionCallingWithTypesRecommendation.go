package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"fmt"
	"github.com/gin-gonic/gin"
	"net/http"
)

type FunctionCallingWithTypesResponse struct {
	Songs   []FunctionCallingDetailResponse `json:"songs"`
	Message string                          `json:"message"`
}

// FunctionCallingWithTypesRecommedation godoc
// @Summary      LLM으로 검색하기
// @Description  LLM의 사용자 입력을 토대로 추천된 노래를 반환합니다. 20개의 노래를 반환합니다
// @Tags         Recommendation
// @Accept       json
// @Produce      json
// @Param        input   body      LlmRequest  true  "인풋"
// @Success      200 {object} pkg.BaseResponseStruct{data=FunctionCallingWithTypesResponse} "성공"
// @Router       /v2/recommend/recommendation/functionCallingWithTypes [post]
// @Security BearerAuth
func FunctionCallingWithTypesRecommedation(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get memberId from the middleware (assumed that the middleware sets the memberId)
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}

		//성별 조회
		if _, ok := c.Get("gender"); !ok {
			pkg.SendToSentryWithStack(c, fmt.Errorf("gender not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - gender not found", nil)
			return
		}

		//
		if _, ok := c.Get("birthYear"); !ok {
			pkg.SendToSentryWithStack(c, fmt.Errorf("birthyear not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - birthyear not found", nil)
			return
		}

		// Get the input from the request body
		llmRequest := LlmRequest{}
		if err := c.ShouldBindJSON(&llmRequest); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		// Ensure memberId is cast to int64
		if _, ok := memberId.(int64); !ok {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId found in context is invalid type"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - invalid memberId type", nil)
			return
		}

		// shortcut: AI 추천은 Go로 다시 만들 때까지 빈 목록
		pkg.BaseResponse(c, http.StatusOK, "ok", FunctionCallingWithTypesResponse{Songs: []FunctionCallingDetailResponse{}, Message: aiPreparingMessage})
	}
}

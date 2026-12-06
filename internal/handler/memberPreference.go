package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"net/http"

	"github.com/gin-gonic/gin"
)

type MemberPreferenceResponse struct {
	VocalRange *string `json:"vocalRange"`
	PreferEasy *bool   `json:"preferEasy"`
	Answered   bool    `json:"answered"`
}

type MemberPreferenceRequest struct {
	VocalRange *string `json:"vocalRange"`
	PreferEasy *bool   `json:"preferEasy"`
}

// GetMemberPreference godoc
// @Summary      내 노래 성향 조회
// @Description  답하지 않았으면 answered=false, 값은 null입니다
// @Tags         Member
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=MemberPreferenceResponse} "성공"
// @Router       /v1/member/preference [get]
// @Security BearerAuth
func GetMemberPreference(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, ok := c.Get("memberId")
		if !ok {
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}
		p, answered, err := airec.LoadPref(c.Request.Context(), db, memberId.(int64))
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		res := MemberPreferenceResponse{PreferEasy: p.PreferEasy, Answered: answered}
		if p.VocalRange != "" {
			res.VocalRange = &p.VocalRange
		}
		pkg.BaseResponse(c, http.StatusOK, "success", res)
	}
}

// PutMemberPreference godoc
// @Summary      내 노래 성향 저장
// @Description  vocalRange는 high, mid, low 또는 null. null을 보내면 "모르겠어요"로 저장됩니다
// @Tags         Member
// @Accept       json
// @Produce      json
// @Param        input   body      MemberPreferenceRequest  true  "인풋"
// @Success      200 {object} pkg.BaseResponseStruct{data=MemberPreferenceResponse} "성공"
// @Router       /v1/member/preference [put]
// @Security BearerAuth
func PutMemberPreference(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, ok := c.Get("memberId")
		if !ok {
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}
		var req MemberPreferenceRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}
		if req.VocalRange != nil && *req.VocalRange != "high" && *req.VocalRange != "mid" && *req.VocalRange != "low" {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - vocalRange must be high, mid, low or null", nil)
			return
		}
		_, err := db.ExecContext(c.Request.Context(), `
			insert into member_preference (member_id, vocal_range, prefer_easy) values ($1, $2, $3)
			on conflict (member_id) do update set vocal_range = excluded.vocal_range, prefer_easy = excluded.prefer_easy`,
			memberId.(int64), req.VocalRange, req.PreferEasy)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", MemberPreferenceResponse{VocalRange: req.VocalRange, PreferEasy: req.PreferEasy, Answered: true})
	}
}

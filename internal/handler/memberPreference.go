package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
)

type MemberPreferenceResponse struct {
	VocalRange *string  `json:"vocalRange"`
	PreferEasy *bool    `json:"preferEasy"`
	Answered   bool     `json:"answered"`
	Tags       []string `json:"tags"`
}

type MemberPreferenceRequest struct {
	VocalRange *string   `json:"vocalRange"`
	PreferEasy *bool     `json:"preferEasy"`
	Tags       *[]string `json:"tags"`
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
		res := MemberPreferenceResponse{PreferEasy: p.PreferEasy, Answered: answered, Tags: p.Tags}
		if res.Tags == nil {
			res.Tags = []string{}
		}
		if p.VocalRange != "" {
			res.VocalRange = &p.VocalRange
		}
		pkg.BaseResponse(c, http.StatusOK, "success", res)
	}
}

// PutMemberPreference godoc
// @Summary      내 노래 성향 저장
// @Description  vocalRange는 high, mid, low 또는 null. null을 보내면 "모르겠어요"로 저장됩니다
// @Description  tags는 취향 태그 키 최대 3개(중복 제거). 필드를 보내지 않으면 기존 태그를 유지하고, []는 지웁니다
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
		var tags any // nil = 안 보냄 → 기존 태그 유지
		if req.Tags != nil {
			uniq := []string{}
			for _, t := range *req.Tags {
				if airec.TagLabel[t] == "" {
					pkg.BaseResponse(c, http.StatusBadRequest, "error - unknown tag "+t, nil)
					return
				}
				if !slices.Contains(uniq, t) {
					uniq = append(uniq, t)
				}
			}
			if len(uniq) > 3 {
				pkg.BaseResponse(c, http.StatusBadRequest, "error - at most 3 tags", nil)
				return
			}
			tags = uniq
		}
		_, err := db.ExecContext(c.Request.Context(), `
			insert into member_preference (member_id, vocal_range, prefer_easy, tags) values ($1, $2, $3, $4::text[])
			on conflict (member_id) do update set vocal_range = excluded.vocal_range, prefer_easy = excluded.prefer_easy,
				tags = coalesce($4::text[], member_preference.tags)`,
			memberId.(int64), req.VocalRange, req.PreferEasy, tags)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		p, _, err := airec.LoadPref(c.Request.Context(), db, memberId.(int64))
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		res := MemberPreferenceResponse{VocalRange: req.VocalRange, PreferEasy: req.PreferEasy, Answered: true, Tags: p.Tags}
		if res.Tags == nil {
			res.Tags = []string{}
		}
		pkg.BaseResponse(c, http.StatusOK, "success", res)
	}
}

package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

type MarketingConsentRequest struct {
	Agreed *bool `json:"agreed" binding:"required"`
}

type MarketingConsentResponse struct {
	Agreed   bool       `json:"agreed"`
	AgreedAt *time.Time `json:"agreedAt"`
}

// PutMarketingConsent godoc
// @Summary      광고성 정보 수신 동의를 저장한다
// @Description  동의 여부를 저장한다. agreedAt은 동의한 시각(동의한 채로 다시 보내면 그대로)이고 철회해도 남는다. 동의한 적이 없으면 null
// @Tags         Member
// @Accept       json
// @Produce      json
// @Param        marketingConsentRequest   body      MarketingConsentRequest  true  "동의 여부"
// @Success      200 {object} pkg.BaseResponseStruct{data=MarketingConsentResponse} "성공"
// @Router       /v1/member/marketing-consent [put]
// @Security BearerAuth
func PutMarketingConsent(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - memberId not found", nil)
			return
		}

		request := MarketingConsentRequest{}
		if err := c.ShouldBindJSON(&request); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		response := MarketingConsentResponse{Agreed: *request.Agreed}
		err := db.QueryRowContext(c.Request.Context(), `
			insert into member_marketing_consent (member_id, agreed, agreed_at)
			values ($1, $2::boolean, case when $2::boolean then now() end)
			on conflict (member_id) do update set
				agreed = excluded.agreed,
				agreed_at = case when excluded.agreed and not member_marketing_consent.agreed then now() else member_marketing_consent.agreed_at end,
				updated_at = now()
			returning agreed_at`, memberId, *request.Agreed).Scan(&response.AgreedAt)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		pkg.BaseResponse(c, http.StatusOK, "success", response)
	}
}

// GetMarketingConsent godoc
// @Summary      광고성 정보 수신 동의를 가져온다
// @Description  서버에 저장된 동의 여부. 저장한 적이 없으면 agreed=false, agreedAt=null. agreedAt은 PUT과 같다
// @Tags         Member
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=MarketingConsentResponse} "성공"
// @Router       /v1/member/marketing-consent [get]
// @Security BearerAuth
func GetMarketingConsent(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - memberId not found", nil)
			return
		}

		response := MarketingConsentResponse{}
		err := db.QueryRowContext(c.Request.Context(),
			`select agreed, agreed_at from member_marketing_consent where member_id = $1`, memberId).
			Scan(&response.Agreed, &response.AgreedAt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		pkg.BaseResponse(c, http.StatusOK, "success", response)
	}
}

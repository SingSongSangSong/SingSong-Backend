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
	// 종류별 선택. 1.8.5 앱은 보내지 않는다.
	NewSong   *bool `json:"newSong"`
	PeerChart *bool `json:"peerChart"`
	Weekend   *bool `json:"weekend"`
}

type MarketingConsentResponse struct {
	Agreed    bool       `json:"agreed"`
	AgreedAt  *time.Time `json:"agreedAt"`
	NewSong   bool       `json:"newSong"`
	PeerChart bool       `json:"peerChart"`
	Weekend   bool       `json:"weekend"` // 앱이 폰에 예약하는 금·토 알림. 서버는 저장만 한다
}

// PutMarketingConsent godoc
// @Summary      광고성 정보 수신 동의를 저장한다
// @Description  동의 여부를 저장한다. agreedAt은 동의한 시각(동의한 채로 다시 보내면 그대로)이고 철회해도 남는다. 동의한 적이 없으면 null. newSong·peerChart·weekend는 안 보내면 그대로이고, 거부에서 동의로 바뀔 때만 true가 된다
// @Tags         Member
// @Accept       json
// @Produce      json
// @Param        marketingConsentRequest   body      MarketingConsentRequest  true  "동의 여부와 종류별 선택"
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
			insert into member_marketing_consent as c (member_id, agreed, agreed_at, new_song, peer_chart, weekend)
			values ($1, $2::boolean, case when $2::boolean then now() end,
				coalesce($3::boolean, true), coalesce($4::boolean, true), coalesce($5::boolean, true))
			on conflict (member_id) do update set
				agreed = excluded.agreed,
				agreed_at = case when excluded.agreed and not c.agreed then now() else c.agreed_at end,
				new_song = coalesce($3::boolean, c.new_song or (excluded.agreed and not c.agreed)),
				peer_chart = coalesce($4::boolean, c.peer_chart or (excluded.agreed and not c.agreed)),
				weekend = coalesce($5::boolean, c.weekend or (excluded.agreed and not c.agreed)),
				updated_at = now()
			returning agreed_at, new_song, peer_chart, weekend`,
			memberId, *request.Agreed, request.NewSong, request.PeerChart, request.Weekend).
			Scan(&response.AgreedAt, &response.NewSong, &response.PeerChart, &response.Weekend)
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
// @Description  서버에 저장된 동의 여부. 저장한 적이 없으면 agreed=false, agreedAt=null, 종류는 모두 true. agreedAt은 PUT과 같다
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

		response := MarketingConsentResponse{NewSong: true, PeerChart: true, Weekend: true}
		err := db.QueryRowContext(c.Request.Context(),
			`select agreed, agreed_at, new_song, peer_chart, weekend from member_marketing_consent where member_id = $1`, memberId).
			Scan(&response.Agreed, &response.AgreedAt, &response.NewSong, &response.PeerChart, &response.Weekend)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		pkg.BaseResponse(c, http.StatusOK, "success", response)
	}
}

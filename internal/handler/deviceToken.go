package handler

import (
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/volatiletech/null/v8"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"log"
	"net/http"
	"time"
)

// ActivateDeviceToken turns on pushes to this phone in lang (see appLang).
func ActivateDeviceToken(db *sql.DB, deviceToken string, memberId int64, lang string) {
	if deviceToken == "" {
		return
	}
	ctx := context.Background()
	// 한 폰은 지금 로그인한 회원의 알림만 받는다
	if _, err := db.ExecContext(ctx, `update member_device_token set is_activate = false where device_token = $1 and member_id <> $2`, deviceToken, memberId); err != nil {
		log.Printf("error - %s", err.Error())
	}
	res, err := db.ExecContext(ctx, `update member_device_token set is_activate = true, lang = nullif($3, '') where member_id = $1 and device_token = $2`, memberId, deviceToken, lang)
	if err != nil {
		log.Printf("error - %s", err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return
	}
	if _, err := db.ExecContext(ctx, `insert into member_device_token (member_id, device_token, is_activate, lang) values ($1, $2, true, nullif($3, ''))`, memberId, deviceToken, lang); err != nil {
		log.Printf("error - %s", err.Error())
	}
}

type MemberLangRequest struct {
	DeviceToken string `json:"deviceToken" binding:"required"`
	Lang        string `json:"lang" binding:"oneof=ko en vi th id"`
}

// PutMemberLang godoc
// @Summary      앱 언어 바꾸기
// @Description  이 폰으로 가는 푸시를 고른 언어로 보냅니다.
// @Tags         Member
// @Accept       json
// @Produce      json
// @Param        MemberLangRequest  body  MemberLangRequest  true  "ko, en, vi, th, id"
// @Success      200 {object} pkg.BaseResponseStruct{} "성공"
// @Failure      400 "언어나 토큰이 없으면 400 실패"
// @Router       /v1/member/lang [put]
// @Security     BearerAuth
func PutMemberLang(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body MemberLangRequest
		if err := c.ShouldBindJSON(&body); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid body", nil)
			return
		}
		if _, err := db.ExecContext(c.Request.Context(), `update member_device_token set lang = nullif($3, '') where member_id = $1 and device_token = $2`,
			c.GetInt64("memberId"), body.DeviceToken, appLang(body.Lang)); err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - lang", nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

func InvalidateAllDeviceTokens(db *sql.DB, memberId int64) {
	ctx := context.Background()
	rowsAffected, err := models.MemberDeviceTokens(
		qm.Where("member_id = ?", memberId),
	).UpdateAll(ctx, db, models.M{
		"is_activate": null.BoolFrom(false),
		"deleted_at":  null.TimeFrom(time.Now()),
	})
	if err != nil {
		log.Printf("error - %s", err.Error())
	}
	log.Printf("Success! Rows affected: %d", rowsAffected)
}

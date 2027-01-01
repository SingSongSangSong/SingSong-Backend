package handler

import (
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"errors"
	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/auth"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
	"github.com/volatiletech/null/v8"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"net/http"
	"time"
)

type MemberResponse struct {
	Nickname  string `json:"nickname"`
	Birthyear int    `json:"birthYear"`
	Gender    string `json:"gender"`
	Email     string `json:"email"`
}

// GetMemberInfo godoc
// @Summary      Member의 정보를 가져온다
// @Description  사용자 정보 조회
// @Tags         Member
// @Accept       json
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=MemberResponse} "성공"
// @Router       /v1/member [get]
// @Security BearerAuth
func GetMemberInfo(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get memberId from context
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - memberId not found", nil)
			return
		}

		// Get member info
		member, err := models.Members(qm.Where("member_id = ?", memberId)).One(c.Request.Context(), db)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		// JSON response
		memberResponse := MemberResponse{
			Email:     member.Email,
			Nickname:  member.Nickname.String,
			Birthyear: member.Birthyear.Int,
			Gender:    member.Gender.String,
		}

		pkg.BaseResponse(c, http.StatusOK, "success", memberResponse)
	}
}

// UpdateNicknameRequest Get nickname from request body
type UpdateNicknameRequest struct {
	Nickname string `json:"nickname"`
}

// UpdateNickname godoc
// @Summary      Nickname 업데이트 한다
// @Description  Nickname 업데이트 한다
// @Tags         Member
// @Accept       json
// @Produce      json
// @Param 	  	updateNicknameRequest   body      UpdateNicknameRequest  true  "닉네임"
// @Success      200 {object} pkg.BaseResponseStruct{data=MemberResponse} "성공"
// @Router       /v1/member/nickname [patch]
// @Security BearerAuth
func UpdateNickname(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get memberId from context
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - memberId not found", nil)
			return
		}

		updateNicknameRequest := UpdateNicknameRequest{}
		if err := c.ShouldBindJSON(&updateNicknameRequest); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		// soft delete
		_, err := models.Members(
			qm.Where("member_id = ?", memberId), qm.And("deleted_at IS NULL"),
		).UpdateAll(c.Request.Context(), db, models.M{"nickname": null.StringFrom(updateNicknameRequest.Nickname)})
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		// JSON response
		memberResponse := MemberResponse{
			Nickname: updateNicknameRequest.Nickname,
		}

		pkg.BaseResponse(c, http.StatusOK, "success", memberResponse)
	}
}

// DeleteEmailUser removes the account that holds an email member's address and password.
type DeleteEmailUser func(ctx context.Context, email string) error

func FirebaseDeleteEmailUser(app *firebase.App) DeleteEmailUser {
	return func(ctx context.Context, email string) error {
		if app == nil {
			return errors.New("firebase is not configured")
		}
		client, err := app.Auth(ctx)
		if err != nil {
			return err
		}
		user, err := client.GetUserByEmail(ctx, email)
		if err == nil {
			err = client.DeleteUser(ctx, user.UID)
		}
		if auth.IsUserNotFound(err) {
			return nil
		}
		return err
	}
}

type WithdrawRequest struct {
	RefreshToken string `json:"refreshToken"`
}

// Withdraw godoc
// @Summary      멤버 회원 탈퇴
// @Description  멤버 회원 탈퇴
// @Tags         Member
// @Accept       json
// @Produce      json
// @Param        refreshToken   body      WithdrawRequest  true  "refreshToken"
// @Success      200 {object} pkg.BaseResponseStruct{} "성공"
// @Router       /v1/member/withdraw [post]
// @Security BearerAuth
func Withdraw(db *sql.DB, redis *redis.Client, deleteEmailUser DeleteEmailUser) gin.HandlerFunc {
	return func(c *gin.Context) {
		withdrawRequest := &WithdrawRequest{}
		if err := c.ShouldBindJSON(&withdrawRequest); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		// Get memberId from context
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - memberId not found", nil)
			return
		}

		// 이메일 회원의 주소와 비밀번호는 Firebase에 있다. 못 지우면 탈퇴를 멈춘다
		var email string
		err := db.QueryRowContext(c.Request.Context(), `select email from member where member_id = $1 and provider = $2 and deleted_at is null`, memberId, EMAIL_PROVIDER).Scan(&email)
		if err == nil {
			err = deleteEmailUser(c.Request.Context(), email)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		go InvalidateAllDeviceTokens(db, memberId.(int64))

		// 공개 보관함은 탈퇴와 함께 비공개로 (둘러보기·추천·좋아요에서 사라짐)
		if _, err := db.ExecContext(c.Request.Context(), `update keep_list set is_public = false where member_id = $1`, memberId); err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		// 이 회원이 연 코노 방, 적어 둔 키, 광고 수신 동의, 남의 노래를 담아 간 기록, AI가 질문을 이해한 기록을 지운다. 회원 행은 남으므로 직접 지운다
		for _, query := range []string{`delete from room where host_member_id = $1`, `delete from member_song_key where member_id = $1`, `delete from member_marketing_consent where member_id = $1`,
			`delete from kono_song_pick where $1 in (owner_id, picker_id)`,
			`update llm_search_log set plan = null where member_id = $1 and plan is not null`} {
			_, err := db.ExecContext(c.Request.Context(), query, memberId)
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "42703" { // no plan column yet, so nothing to erase
				continue
			}
			if err != nil {
				pkg.SendToSentryWithStack(c, err)
				pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
				return
			}
		}

		// 활동 기록과 곡 평가는 통계로 남기되 복사된 성별·출생연도는 지운다
		for _, table := range []string{"member_action", "song_review"} {
			if _, err := db.ExecContext(c.Request.Context(), `update `+table+` set gender = null, birthyear = null where member_id = $1`, memberId); err != nil {
				pkg.SendToSentryWithStack(c, err)
				pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
				return
			}
		}

		// Delete member. email은 not null이라 빈 값으로 지운다
		_, err = models.Members(qm.Where("member_id = ? AND deleted_at is null", memberId)).
			UpdateAll(c.Request.Context(), db, models.M{
				"deleted_at": time.Now(),
				"nickname":   "(알수없음)",
				"email":      "",
				"gender":     nil,
				"birthyear":  nil,
			})
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		// 위치 동의와 코노 지도에 띄운 노래는 회원을 지운 뒤에: 겹친 요청이 되살리지 못한다
		if err := eraseKonoSongs(c.Request.Context(), db, memberId.(int64)); err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		// 코노 평가는 남기되 누구 것인지 끊는다. 정확한 시각은 다른 기록과 맞춰 볼 수 있어 날짜까지만 남긴다. SAMPLE 평가는 익명이 되면 평균에 들어가므로 그대로 둔다
		if _, err := db.ExecContext(c.Request.Context(), `update kono_rating r set member_id = null, updated_at = date_trunc('day', r.updated_at)
				from member m where m.member_id = r.member_id and m.provider <> 'SAMPLE' and r.member_id = $1`, memberId); err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		// Delete redis
		err = errors.Join(redis.Del(c, lastTagKey(memberId.(int64))).Err(), revokeRefreshToken(c, redis, withdrawRequest.RefreshToken))
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

type LogoutRequest struct {
	RefreshToken string `json:"refreshToken"`
	DeviceToken  string `json:"deviceToken"` // 옛 앱은 보내지 않는다
}

// Logout godoc
// @Summary      멤버 회원 로그아웃
// @Description  멤버 회원 로그아웃
// @Tags         Member
// @Accept       json
// @Produce      json
// @Param        request   body      LogoutRequest  true  "refreshToken, deviceToken(선택)"
// @Success      200 {object} pkg.BaseResponseStruct{} "성공"
// @Router       /v1/member/logout [post]
// @Security BearerAuth
func Logout(db *sql.DB, redis *redis.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		logoutRequest := &LogoutRequest{}
		if err := c.ShouldBindJSON(&logoutRequest); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		// 로그아웃한 폰으로는 알림을 보내지 않는다. 실패해도 로그아웃은 막지 않는다
		if logoutRequest.DeviceToken != "" {
			if _, err := db.ExecContext(c.Request.Context(), `update member_device_token set is_activate = false where member_id = $1 and device_token = $2`, c.GetInt64("memberId"), logoutRequest.DeviceToken); err != nil {
				pkg.SendToSentryWithStack(c, err)
			}
		}

		if err := revokeRefreshToken(c, redis, logoutRequest.RefreshToken); err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

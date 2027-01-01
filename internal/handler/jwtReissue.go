package handler

import (
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v4"
	"github.com/redis/go-redis/v9"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"net/http"
	"strconv"
	"time"
)

type ReissueRequest struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
}

// revokedToken: 로그아웃한 토큰의 Redis 값. 지우면 Redis가 비었을 때와 구별할 수 없다
const revokedToken = "revoked"

func parseRefreshToken(token string) (memberID int64, expiresAt time.Time, err error) {
	claims := &Claims{}
	if _, err = jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS512 {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(SECRET_KEY), nil
	}); err != nil {
		return 0, time.Time{}, err
	}
	if claims.Subject != "RefreshToken" || claims.Issuer != JWT_ISSUER {
		return 0, time.Time{}, fmt.Errorf("not a refresh token")
	}
	memberID, err = strconv.ParseInt(claims.Id, 10, 64)
	return memberID, time.Unix(claims.ExpiresAt, 0), err
}

// revokeRefreshToken marks a token as logged out until it expires. An invalid or expired token needs no mark.
func revokeRefreshToken(ctx context.Context, rdb *redis.Client, token string) error {
	_, expiresAt, err := parseRefreshToken(token)
	if err != nil {
		return nil
	}
	return rdb.Set(ctx, token, revokedToken, time.Until(expiresAt)).Err()
}

// Reissue godoc
// @Summary      AccessToken RefreshToken 재발급
// @Description  AccessToken 재발급 및 RefreshToken 재발급 (RTR Refresh Token Rotation)
// @Tags         Reissue
// @Accept       json
// @Produce      json
// @Param        songs   body      ReissueRequest  true  "accessToken 및 refreshToken"
// @Success      200 {object} pkg.BaseResponseStruct{data=LoginResponse} "성공"
// @Router       /v1/member/reissue [post]
func Reissue(rdb *redis.Client, db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		reissueRequest := &ReissueRequest{}
		if err := c.ShouldBindJSON(&reissueRequest); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "JSON BINDING error - "+err.Error(), nil)
			return
		}
		memberID, _, err := parseRefreshToken(reissueRequest.RefreshToken)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid refresh token", nil)
			return
		}

		payload, err := rdb.Get(c, reissueRequest.RefreshToken).Result()
		if payload == revokedToken {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - logged out", nil)
			return
		}
		claims := &Claims{}
		if err != nil || json.Unmarshal([]byte(payload), claims) != nil {
			// Redis는 디스크가 없어 재시작하면 빈다. 서명이 맞는 토큰이면 DB의 회원으로 다시 만든다
			m, err := models.Members(qm.Where("member_id = ? AND deleted_at is null", memberID)).One(c.Request.Context(), db)
			if errors.Is(err, sql.ErrNoRows) {
				pkg.BaseResponse(c, http.StatusBadRequest, "error - no such member", nil)
				return
			}
			if err != nil {
				pkg.SendToSentryWithStack(c, err)
				pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
				return
			}
			claims = &Claims{Email: m.Email, MemberId: m.MemberID, Gender: m.Gender.String, BirthYear: strconv.Itoa(m.Birthyear.Int)}
		}

		// accessToken, refreshToken 생성
		accessTokenString, refreshTokenString, tokenErr := createAccessTokenAndRefreshTokenV2(c, rdb, claims, claims.BirthYear, claims.Gender, claims.MemberId)

		if tokenErr != nil {
			pkg.SendToSentryWithStack(c, tokenErr)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - cannot create token "+tokenErr.Error(), nil)
			return
		}

		// JSON 응답 생성
		loginResponse := LoginResponse{
			AccessToken:  accessTokenString,
			RefreshToken: refreshTokenString,
		}

		// accessToken, refreshToken 반환
		pkg.BaseResponse(c, http.StatusOK, "success", loginResponse)
	}
}

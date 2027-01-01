package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"fmt"
	"github.com/golang-jwt/jwt/v4"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tokenActive(t *testing.T, db *sql.DB, member int64, token string) bool {
	t.Helper()
	var active bool
	require.NoError(t, db.QueryRow(`select is_activate from member_device_token where member_id = $1 and device_token = $2`, member, token).Scan(&active))
	return active
}

func TestActivateDeviceTokenTakesOverPhone(t *testing.T) {
	db := pkg.NewTestPG(t)
	a, b := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")

	ActivateDeviceToken(db, "t1", a, "")
	ActivateDeviceToken(db, "t2", a, "") // another phone of A stays on
	ActivateDeviceToken(db, "t1", b, "")
	assert.False(t, tokenActive(t, db, a, "t1"))
	assert.True(t, tokenActive(t, db, a, "t2"))
	assert.True(t, tokenActive(t, db, b, "t1"))

	ActivateDeviceToken(db, "t1", a, "") // A logs in again on the same phone
	assert.True(t, tokenActive(t, db, a, "t1"))
	assert.False(t, tokenActive(t, db, b, "t1"))
}

func TestLogoutTurnsOffDeviceToken(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	a, b := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	ActivateDeviceToken(db, "t1", a, "")
	ActivateDeviceToken(db, "t2", a, "")
	ActivateDeviceToken(db, "t3", b, "")

	refresh, err := jwt.NewWithClaims(jwt.SigningMethodHS512, Claims{StandardClaims: jwt.StandardClaims{
		Id: fmt.Sprint(a), Subject: "RefreshToken", Issuer: JWT_ISSUER, ExpiresAt: time.Now().Add(time.Hour).Unix()}}).SignedString([]byte(SECRET_KEY))
	require.NoError(t, err)
	logout := func(body string) {
		t.Helper()
		body = strings.Replace(body, `"r"`, `"`+refresh+`"`, 1)
		require.NoError(t, rdb.Set(t.Context(), refresh, "{}", 0).Err())
		c, rec := pkg.NewTestGinContext("POST", "/v1/member/logout", body)
		c.Set("memberId", a)
		Logout(db, rdb)(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, revokedToken, rdb.Get(t.Context(), refresh).Val())
	}

	logout(`{"refreshToken":"r"}`) // released apps send no deviceToken
	assert.True(t, tokenActive(t, db, a, "t1"))

	logout(`{"refreshToken":"r","deviceToken":"t3"}`) // another member's token is not touched
	assert.True(t, tokenActive(t, db, b, "t3"))

	logout(`{"refreshToken":"r","deviceToken":"t1"}`)
	assert.False(t, tokenActive(t, db, a, "t1"))
	assert.True(t, tokenActive(t, db, a, "t2"))

	db.Close() // failing to turn the token off must not block logout
	logout(`{"refreshToken":"r","deviceToken":"t2"}`)
}

func tokenLang(t *testing.T, db *sql.DB, member int64, token string) string {
	t.Helper()
	var lang sql.NullString
	require.NoError(t, db.QueryRow(`select lang from member_device_token where member_id = $1 and device_token = $2`, member, token).Scan(&lang))
	return lang.String
}

func TestDeviceTokenLang(t *testing.T) {
	db := pkg.NewTestPG(t)
	a, b := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	ActivateDeviceToken(db, "t1", a, "th")
	ActivateDeviceToken(db, "t2", b, "")
	assert.Equal(t, "th", tokenLang(t, db, a, "t1"))
	assert.Equal(t, "", tokenLang(t, db, b, "t2"))
	ActivateDeviceToken(db, "t1", a, "") // logging in again from an old, Korean-only app
	assert.Equal(t, "", tokenLang(t, db, a, "t1"))

	put := func(body string) int {
		t.Helper()
		c, rec := pkg.NewTestGinContext("PUT", "/api/v1/member/lang", body)
		c.Set("memberId", a)
		PutMemberLang(db)(c)
		return rec.Code
	}
	assert.Equal(t, http.StatusOK, put(`{"deviceToken":"t1","lang":"vi"}`))
	assert.Equal(t, "vi", tokenLang(t, db, a, "t1"))
	assert.Equal(t, http.StatusOK, put(`{"deviceToken":"t2","lang":"vi"}`))
	assert.Equal(t, "", tokenLang(t, db, b, "t2"), "another member's phone is not touched")
	for _, bad := range []string{`{"deviceToken":"t1","lang":"xx"}`, `{"deviceToken":"t1"}`, `{"lang":"en"}`, `{`} {
		assert.Equal(t, http.StatusBadRequest, put(bad), bad)
	}
	assert.Equal(t, "vi", tokenLang(t, db, a, "t1"))
	assert.Equal(t, http.StatusOK, put(`{"deviceToken":"t1","lang":"ko"}`))
	assert.Equal(t, "", tokenLang(t, db, a, "t1"))
}

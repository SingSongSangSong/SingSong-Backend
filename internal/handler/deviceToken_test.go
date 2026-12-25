package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"net/http"
	"testing"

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

	ActivateDeviceToken(db, "t1", a)
	ActivateDeviceToken(db, "t2", a) // another phone of A stays on
	ActivateDeviceToken(db, "t1", b)
	assert.False(t, tokenActive(t, db, a, "t1"))
	assert.True(t, tokenActive(t, db, a, "t2"))
	assert.True(t, tokenActive(t, db, b, "t1"))

	ActivateDeviceToken(db, "t1", a) // A logs in again on the same phone
	assert.True(t, tokenActive(t, db, a, "t1"))
	assert.False(t, tokenActive(t, db, b, "t1"))
}

func TestLogoutTurnsOffDeviceToken(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	a, b := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	ActivateDeviceToken(db, "t1", a)
	ActivateDeviceToken(db, "t2", a)
	ActivateDeviceToken(db, "t3", b)

	logout := func(body string) {
		t.Helper()
		require.NoError(t, rdb.Set(t.Context(), "r", "x", 0).Err())
		c, rec := pkg.NewTestGinContext("POST", "/v1/member/logout", body)
		c.Set("memberId", a)
		Logout(db, rdb)(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Zero(t, rdb.Exists(t.Context(), "r").Val())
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

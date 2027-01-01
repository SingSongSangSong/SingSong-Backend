package handler

import (
	"SingSong-Server/internal/pkg"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReissue(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	oldAccess, oldRefresh, oldSecret, oldIssuer := JWT_ACCESS_VALIDITY_SECONDS, JWT_REFRESH_VALIDITY_SECONDS, SECRET_KEY, JWT_ISSUER
	defer func() {
		JWT_ACCESS_VALIDITY_SECONDS, JWT_REFRESH_VALIDITY_SECONDS, SECRET_KEY, JWT_ISSUER = oldAccess, oldRefresh, oldSecret, oldIssuer
	}()
	JWT_ACCESS_VALIDITY_SECONDS, JWT_REFRESH_VALIDITY_SECONDS, SECRET_KEY, JWT_ISSUER = "60", "600", "test-secret", "test-issuer"

	issue := func(member int64) (access, refresh string) {
		t.Helper()
		c, _ := pkg.NewTestGinContext("POST", "/", "")
		access, refresh, err := createAccessTokenAndRefreshTokenV2(c, rdb, &Claims{}, "1999", "MALE", member)
		require.NoError(t, err)
		return access, refresh
	}
	reissue := func(r *redis.Client, token string) (int, int64) {
		t.Helper()
		c, rec := pkg.NewTestGinContext("POST", "/", fmt.Sprintf(`{"refreshToken":%q}`, token))
		Reissue(r, db)(c)
		var out struct{ Data LoginResponse }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		claims := &Claims{}
		if out.Data.AccessToken != "" {
			_, err := jwt.ParseWithClaims(out.Data.AccessToken, claims, func(*jwt.Token) (any, error) { return []byte(SECRET_KEY), nil })
			require.NoError(t, err)
		}
		return rec.Code, claims.MemberId
	}
	flush := func() { require.NoError(t, rdb.FlushDB(t.Context()).Err()) }
	works := func(r *redis.Client, token string, member int64, msg string) {
		t.Helper()
		code, got := reissue(r, token)
		assert.Equal(t, http.StatusOK, code, msg)
		assert.Equal(t, member, got, msg)
	}
	refused := func(token, msg string) {
		t.Helper()
		code, _ := reissue(rdb, token)
		assert.Equal(t, http.StatusBadRequest, code, msg)
	}

	m := addProviderMember(t, db, "kakao")
	access, refresh := issue(m)
	works(rdb, refresh, m, "token known to redis")
	flush()
	works(rdb, refresh, m, "redis restarted empty")
	works(redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"}), refresh, m, "redis is down")

	sign := func(secret, subject, issuer string, exp time.Duration) string {
		s, err := jwt.NewWithClaims(jwt.SigningMethodHS512, Claims{StandardClaims: jwt.StandardClaims{
			Id: fmt.Sprint(m), Subject: subject, Issuer: issuer, ExpiresAt: time.Now().Add(exp).Unix()}}).SignedString([]byte(secret))
		require.NoError(t, err)
		return s
	}
	refused("", "empty")
	refused(access, "access token")
	refused(sign("other", "RefreshToken", "test-issuer", time.Hour), "forged")
	refused(sign("test-secret", "RefreshToken", "elsewhere", time.Hour), "other issuer")
	refused(sign("test-secret", "RefreshToken", "test-issuer", -time.Hour), "expired")
	require.NoError(t, rdb.Set(t.Context(), GOOGLE_PROVIDER, `{"provider":"GOOGLE_KEY"}`, time.Minute).Err())
	refused(GOOGLE_PROVIDER, "another redis key")

	logout := func(token string) {
		t.Helper()
		code, _ := callKeep(t, Logout(db, rdb), m, "POST", "/", fmt.Sprintf(`{"refreshToken":%q}`, token))
		require.Equal(t, http.StatusOK, code)
	}
	_, refresh = issue(m)
	logout(refresh)
	refused(refresh, "logged out")
	flush()
	logout(refresh) // the token is no longer in redis, but must still be marked
	refused(refresh, "logged out after redis restarted")
	logout(GOOGLE_PROVIDER)
	require.NoError(t, rdb.Set(t.Context(), GOOGLE_PROVIDER, "x", time.Minute).Err())
	logout(GOOGLE_PROVIDER)
	assert.Equal(t, int64(1), rdb.Exists(t.Context(), GOOGLE_PROVIDER).Val(), "logout only touches tokens")

	_, refresh = issue(m)
	code, _ := callKeep(t, Withdraw(db, rdb, nil), m, "POST", "/", fmt.Sprintf(`{"refreshToken":%q}`, refresh))
	require.Equal(t, http.StatusOK, code)
	refused(refresh, "withdrawn")
	flush()
	refused(refresh, "withdrawn, redis restarted")
}

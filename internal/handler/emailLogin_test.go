package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testProject = "test-project"

func signIDToken(t *testing.T, key *rsa.PrivateKey, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k"
	s, err := tok.SignedString(key)
	require.NoError(t, err)
	return s
}

func TestEmailLogin(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	oldProject, oldAccess, oldRefresh := FIREBASE_PROJECT_ID, JWT_ACCESS_VALIDITY_SECONDS, JWT_REFRESH_VALIDITY_SECONDS
	defer func() {
		FIREBASE_PROJECT_ID, JWT_ACCESS_VALIDITY_SECONDS, JWT_REFRESH_VALIDITY_SECONDS = oldProject, oldAccess, oldRefresh
	}()
	FIREBASE_PROJECT_ID, JWT_ACCESS_VALIDITY_SECONDS, JWT_REFRESH_VALIDITY_SECONDS = testProject, "60", "60"

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	b64 := base64.RawURLEncoding.EncodeToString
	keys, _ := json.Marshal(KeyContainer{Keys: []JsonWebKey{{Kid: "k", Kty: "RSA", N: b64(key.N.Bytes()), E: b64(big.NewInt(int64(key.E)).Bytes())}}})
	dto, _ := json.Marshal(PublicKeyDto{Provider: EMAIL_PROVIDER, Key: string(keys)})
	require.NoError(t, rdb.Set(t.Context(), EMAIL_PROVIDER, dto, time.Minute).Err())

	login := func(change func(jwt.MapClaims)) (int, LoginV2Response) {
		t.Helper()
		claims := jwt.MapClaims{
			"email": "a@test.com", "email_verified": true, "firebase": map[string]any{"sign_in_provider": "password"},
			"iss": "https://securetoken.google.com/" + testProject, "aud": testProject, "exp": time.Now().Add(time.Hour).Unix(),
		}
		change(claims)
		c, rec := pkg.NewTestGinContext("POST", "/v2/member/login", fmt.Sprintf(`{"provider":"EMAIL_KEY","idToken":%q}`, signIDToken(t, key, claims)))
		LoginV2(rdb, db)(c)
		var out struct{ Data LoginV2Response }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out.Data
	}
	same := func(jwt.MapClaims) {}

	for name, change := range map[string]func(jwt.MapClaims){
		"not verified":     func(c jwt.MapClaims) { c["email_verified"] = false },
		"no verified flag": func(c jwt.MapClaims) { delete(c, "email_verified") },
		"verified as text": func(c jwt.MapClaims) { c["email_verified"] = "true" },
		"not a password":   func(c jwt.MapClaims) { c["firebase"] = map[string]any{"sign_in_provider": "google.com"} },
		"no provider":      func(c jwt.MapClaims) { delete(c, "firebase") },
		"other project":    func(c jwt.MapClaims) { c["aud"] = "someone-else" },
		"other issuer":     func(c jwt.MapClaims) { c["iss"] = "https://securetoken.google.com/someone-else" },
	} {
		code, _ := login(change)
		assert.Equal(t, http.StatusBadRequest, code, name)
	}
	assert.Equal(t, 0, countRows(t, db, "member where provider = 'EMAIL_KEY'"), "a refused token makes no member")

	code, res := login(same)
	require.Equal(t, http.StatusOK, code)
	assert.True(t, res.IsInfoRequired)
	assert.NotEmpty(t, res.AccessToken)
	code, res = login(same)
	require.Equal(t, http.StatusOK, code)
	assert.False(t, res.IsInfoRequired, "the second login finds the member")
	assert.Equal(t, 1, countRows(t, db, "member where provider = 'EMAIL_KEY' and email = 'a@test.com'"))

	FIREBASE_PROJECT_ID = ""
	code, _ = login(func(c jwt.MapClaims) { c["iss"], c["aud"] = "https://securetoken.google.com/", "" })
	assert.Equal(t, http.StatusBadRequest, code, "not configured")
}

// 애플은 email_verified를 글자 "true"로도 보낸다. 토큰을 읽는 것 자체가 실패하면 애플 로그인이 막힌다
func TestAppleVerifiedAsText(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	for _, verified := range []any{"true", true} {
		tok := signIDToken(t, key, jwt.MapClaims{"email": "a@test.com", "email_verified": verified, "iss": "apple", "aud": "app", "exp": time.Now().Add(time.Hour).Unix()})
		c, err := validateSignature(tok, &key.PublicKey, []string{"apple"}, []string{"app"})
		require.NoError(t, err)
		assert.Equal(t, "a@test.com", c.Email)
	}
}

func TestWithdrawEmailMember(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	email, kakao := addProviderMember(t, db, EMAIL_PROVIDER), addProviderMember(t, db, "KAKAO_KEY")
	var address string
	require.NoError(t, db.QueryRow(`select email from member where member_id = $1`, email).Scan(&address))

	var deleted []string
	var fail error
	withdraw := func(member int64) int {
		code, _ := callKeep(t, Withdraw(db, rdb, func(_ context.Context, e string) error {
			deleted = append(deleted, e)
			return fail
		}), member, "POST", "/", `{"refreshToken":"x"}`)
		return code
	}
	alive := func(member int64) int { return countRows(t, db, "member where deleted_at is null and member_id = $1", member) }

	require.Equal(t, http.StatusOK, withdraw(kakao))
	assert.Empty(t, deleted, "only email members have a Firebase account")

	fail = errors.New("firebase down")
	assert.Equal(t, http.StatusInternalServerError, withdraw(email))
	assert.Equal(t, 1, alive(email), "the address must not be left behind in Firebase")

	fail, deleted = nil, nil
	require.Equal(t, http.StatusOK, withdraw(email))
	assert.Equal(t, []string{address}, deleted)
	assert.Zero(t, alive(email))

	assert.Error(t, FirebaseDeleteEmailUser(nil)(t.Context(), "a@test.com"), "firebase not configured")
}

package handler

import (
	"SingSong-Server/internal/pkg"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func firstListPublic(t *testing.T, db *sql.DB, email string) bool {
	t.Helper()
	var public bool
	require.Eventually(t, func() bool { // the list is made in a goroutine after the login answer
		return db.QueryRow(`select kl.is_public from keep_list kl join member m using (member_id) where m.email like $1`, email).Scan(&public) == nil
	}, 3*time.Second, 20*time.Millisecond)
	return public
}

func TestSignupFirstKeepListPublic(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	oldIDs, oldAccess, oldRefresh := GOOGLE_CLIENT_IDS, JWT_ACCESS_VALIDITY_SECONDS, JWT_REFRESH_VALIDITY_SECONDS
	defer func() {
		GOOGLE_CLIENT_IDS, JWT_ACCESS_VALIDITY_SECONDS, JWT_REFRESH_VALIDITY_SECONDS = oldIDs, oldAccess, oldRefresh
	}()
	GOOGLE_CLIENT_IDS, JWT_ACCESS_VALIDITY_SECONDS, JWT_REFRESH_VALIDITY_SECONDS = "app", "60", "60"

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	b64 := base64.RawURLEncoding.EncodeToString
	keys, _ := json.Marshal(KeyContainer{Keys: []JsonWebKey{{Kid: "k", Kty: "RSA", N: b64(key.N.Bytes()), E: b64(big.NewInt(int64(key.E)).Bytes())}}})
	dto, _ := json.Marshal(PublicKeyDto{Provider: GOOGLE_PROVIDER, Key: string(keys)})
	require.NoError(t, rdb.Set(t.Context(), GOOGLE_PROVIDER, dto, time.Minute).Err())

	login := func(email, extra string) {
		t.Helper()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, &Claims{Email: email, StandardClaims: jwt.StandardClaims{
			Issuer: GOOGLE_ISSUERS[0], Audience: "app", ExpiresAt: time.Now().Add(time.Hour).Unix(),
		}})
		tok.Header["kid"] = "k"
		idToken, err := tok.SignedString(key)
		require.NoError(t, err)
		c, rec := pkg.NewTestGinContext("POST", "/v2/member/login", fmt.Sprintf(`{"provider":%q,"idToken":%q%s}`, GOOGLE_PROVIDER, idToken, extra))
		LoginV2(rdb, db)(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}

	login("new@test.com", `,"publicKeepList":true`)
	assert.True(t, firstListPublic(t, db, "new@test.com"))

	login("old@test.com", "") // released apps never tell the member that the list is public
	assert.False(t, firstListPublic(t, db, "old@test.com"))
	login("old@test.com", `,"publicKeepList":true`) // an existing member updates the app and logs in again
	time.Sleep(100 * time.Millisecond)
	assert.False(t, firstListPublic(t, db, "old@test.com"))

	c, rec := pkg.NewTestGinContext("POST", "/v2/member/login", `{"provider":"Anonymous","publicKeepList":true}`)
	LoginV2(rdb, db)(c)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.False(t, firstListPublic(t, db, "Anonymous+%"), "guests cannot publish")
}

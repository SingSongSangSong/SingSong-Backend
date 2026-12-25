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

	first := func(email string) (nickname, list string) {
		t.Helper()
		require.Eventually(t, func() bool {
			return db.QueryRow(`select m.nickname, kl.keep_name from keep_list kl join member m using (member_id) where m.email = $1`, email).Scan(&nickname, &list) == nil
		}, 3*time.Second, 20*time.Millisecond)
		return
	}
	login("thai@test.com", `,"lang":"th","deviceToken":"phone"`)
	nickname, list := first("thai@test.com")
	assert.Regexp(t, `^[A-Z][a-z]+ [A-Z][a-z]+$`, nickname)
	assert.Equal(t, "My playlist", list)
	var lang string
	require.Eventually(t, func() bool {
		return db.QueryRow(`select lang from member_device_token where device_token = 'phone'`).Scan(&lang) == nil
	}, 3*time.Second, 20*time.Millisecond)
	assert.Equal(t, "th", lang)

	c, rec = pkg.NewTestGinContext("POST", "/v2/member/login", `{"provider":"Anonymous","lang":"th"}`)
	LoginV2(rdb, db)(c)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Eventually(t, func() bool {
		var n int
		return db.QueryRow(`select count(*) from keep_list kl join member m using (member_id) where m.provider = 'Anonymous' and kl.keep_name = 'My playlist'`).Scan(&n) == nil && n == 1
	}, 3*time.Second, 20*time.Millisecond, "a guest in a foreign app gets an English list name")

	for email, extra := range map[string]string{"ko@test.com": `,"lang":"ko"`, "xx@test.com": `,"lang":"xx"`, "none@test.com": ""} {
		login(email, extra)
		nickname, list = first(email)
		assert.Regexp(t, `^[가-힣]+ [가-힣]+$`, nickname, email)
		assert.Equal(t, nickname+"의 플레이리스트", list, email)
	}
}

func TestDefaultKeepListName(t *testing.T) {
	db := pkg.NewTestPG(t)
	for nickname, want := range map[string]string{"Happy Rabbit": "My playlist", "Tom Kim": "Tom Kim의 플레이리스트", "귀여운 토끼": "귀여운 토끼의 플레이리스트"} {
		var member int64
		require.NoError(t, db.QueryRow(`insert into member (email, provider, nickname) values ($1, 'kakao', $1) returning member_id`, nickname).Scan(&member))
		id, err := defaultKeepList(t.Context(), db, member)
		require.NoError(t, err)
		var got string
		require.NoError(t, db.QueryRow(`select keep_name from keep_list where keep_list_id = $1`, id).Scan(&got))
		assert.Equal(t, want, got)
	}
}

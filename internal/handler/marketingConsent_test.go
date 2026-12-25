package handler

import (
	"database/sql"
	"net/http"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func putConsent(t *testing.T, db *sql.DB, member int64, body string) (int, map[string]any) {
	t.Helper()
	return callKeep(t, PutMarketingConsent(db), member, "PUT", "/v1/member/marketing-consent", body)
}

func consentRow(t *testing.T, db *sql.DB, member int64) (agreed bool, agreedAt sql.NullTime) {
	t.Helper()
	require.NoError(t, db.QueryRow(`select agreed, agreed_at from member_marketing_consent where member_id = $1`, member).Scan(&agreed, &agreedAt))
	return
}

func TestPutMarketingConsent(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := addProviderMember(t, db, "kakao")

	code, data := putConsent(t, db, me, `{"agreed":true}`)
	require.Equal(t, http.StatusOK, code)
	agreed, first := consentRow(t, db, me)
	assert.True(t, agreed)
	require.True(t, first.Valid)
	assert.Equal(t, true, data["agreed"])
	at, err := time.Parse(time.RFC3339Nano, data["agreedAt"].(string))
	require.NoError(t, err)
	assert.WithinDuration(t, first.Time, at, time.Millisecond)

	code, data = putConsent(t, db, me, `{"agreed":false}`)
	require.Equal(t, http.StatusOK, code)
	agreed, after := consentRow(t, db, me)
	assert.False(t, agreed)
	assert.Equal(t, first, after)
	assert.Equal(t, false, data["agreed"])
	assert.NotNil(t, data["agreedAt"])

	never := addProviderMember(t, db, "kakao")
	code, data = putConsent(t, db, never, `{"agreed":false}`)
	require.Equal(t, http.StatusOK, code)
	assert.Nil(t, data["agreedAt"])

	code, _ = putConsent(t, db, me, `{}`)
	assert.Equal(t, http.StatusBadRequest, code)
}

func TestWithdrawDeletesMarketingConsent(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	gone, stays := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	for _, id := range []int64{gone, stays} {
		code, _ := putConsent(t, db, id, `{"agreed":true}`)
		require.Equal(t, http.StatusOK, code)
	}

	code, _ := callKeep(t, Withdraw(db, rdb), gone, "POST", "/", `{"refreshToken":"x"}`)
	require.Equal(t, http.StatusOK, code)

	assert.Equal(t, 0, countRows(t, db, "member_marketing_consent where member_id = $1", gone))
	assert.Equal(t, 1, countRows(t, db, "member_marketing_consent where member_id = $1", stays))
}

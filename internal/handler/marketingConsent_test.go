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

// agreed_at은 동의한 시각이다. 동의한 채로 다시 보내면 그대로고, 철회 후 다시 동의하면 새로 찍힌다.
func TestPutMarketingConsentKeepsAgreedAt(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := addProviderMember(t, db, "kakao")
	put := func(body string) time.Time {
		code, _ := putConsent(t, db, me, body)
		require.Equal(t, http.StatusOK, code)
		_, at := consentRow(t, db, me)
		require.True(t, at.Valid)
		return at.Time
	}

	first := put(`{"agreed":true}`)
	assert.Equal(t, first, put(`{"agreed":true}`))
	put(`{"agreed":false}`)
	assert.True(t, put(`{"agreed":true}`).After(first))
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

// GET은 서버에 저장된 동의를 돌려준다(다시 로그인했거나 다른 폰에서 스위치를 맞추려고). 행이 없으면 false.
func TestGetMarketingConsent(t *testing.T) {
	db := pkg.NewTestPG(t)
	get := func(member int64) map[string]any {
		code, data := callKeep(t, GetMarketingConsent(db), member, "GET", "/v1/member/marketing-consent", "")
		require.Equal(t, http.StatusOK, code)
		return data
	}

	none := addProviderMember(t, db, "kakao")
	assert.Equal(t, map[string]any{"agreed": false, "agreedAt": nil}, get(none))

	yes := addProviderMember(t, db, "kakao")
	addConsent(t, db, yes, true)
	data := get(yes)
	assert.Equal(t, true, data["agreed"])
	assert.NotNil(t, data["agreedAt"])

	no := addProviderMember(t, db, "kakao")
	addConsent(t, db, no, false)
	assert.Equal(t, false, get(no)["agreed"])
}

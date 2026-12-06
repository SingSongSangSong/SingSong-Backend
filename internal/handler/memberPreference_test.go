package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addTestMember(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('a@b.c', 'kakao', 'MALE', 1990) returning member_id`).Scan(&id))
	return id
}

func callPref(t *testing.T, h gin.HandlerFunc, id int64, method, body string) (int, map[string]any) {
	c, rec := pkg.NewTestGinContext(method, "/preference", body)
	c.Set("memberId", id)
	h(c)
	var out struct{ Data map[string]any }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Data
}

func TestPreferenceRoundTrip(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)

	code, d := callPref(t, GetMemberPreference(db), id, "GET", "")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, map[string]any{"vocalRange": nil, "preferEasy": nil, "answered": false}, d)

	code, _ = callPref(t, PutMemberPreference(db), id, "PUT", `{"vocalRange":"high","preferEasy":true}`)
	assert.Equal(t, http.StatusOK, code)
	_, d = callPref(t, GetMemberPreference(db), id, "GET", "")
	assert.Equal(t, map[string]any{"vocalRange": "high", "preferEasy": true, "answered": true}, d)

	callPref(t, PutMemberPreference(db), id, "PUT", `{"vocalRange":null,"preferEasy":null}`)
	_, d = callPref(t, GetMemberPreference(db), id, "GET", "")
	assert.Equal(t, map[string]any{"vocalRange": nil, "preferEasy": nil, "answered": true}, d)
}

func TestPreferenceRejectsBadValue(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	code, _ := callPref(t, PutMemberPreference(db), id, "PUT", `{"vocalRange":"super","preferEasy":true}`)
	assert.Equal(t, http.StatusBadRequest, code)
}

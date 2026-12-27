package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func callFeedback(db *sql.DB, member int64, logID, body string) int {
	c, rec := pkg.NewTestGinContext("PUT", "/feedback", body)
	c.Set("memberId", member)
	c.Params = gin.Params{{Key: "logId", Value: logID}}
	AiFeedback(db)(c)
	return rec.Code
}

func addSearchLog(t *testing.T, db *sql.DB, member int64) string {
	t.Helper()
	var id string
	require.NoError(t, db.QueryRow(`insert into llm_search_log (member_id, search_text) values ($1, '발라드') returning llm_search_log_id`, member).Scan(&id))
	return id
}

func goodOf(t *testing.T, db *sql.DB, logID string) sql.NullBool {
	t.Helper()
	var g sql.NullBool
	require.NoError(t, db.QueryRow(`select good from llm_search_log where llm_search_log_id = $1`, logID).Scan(&g))
	return g
}

func TestAiFeedbackSavesAndOverwrites(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := addTestMember(t, db)
	row := addSearchLog(t, db, me)
	assert.False(t, goodOf(t, db, row).Valid) // not rated yet

	assert.Equal(t, http.StatusOK, callFeedback(db, me, row, `{"good":true}`))
	assert.Equal(t, sql.NullBool{Bool: true, Valid: true}, goodOf(t, db, row))

	assert.Equal(t, http.StatusOK, callFeedback(db, me, row, `{"good":false}`))
	assert.Equal(t, sql.NullBool{Bool: false, Valid: true}, goodOf(t, db, row))
}

func TestAiFeedbackOnlyOwnAnswers(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := addTestMember(t, db)
	var other int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider) values ('x@y.z', 'kakao') returning member_id`).Scan(&other))
	theirs := addSearchLog(t, db, other)

	assert.Equal(t, http.StatusNotFound, callFeedback(db, me, theirs, `{"good":false}`))
	assert.False(t, goodOf(t, db, theirs).Valid)
	assert.Equal(t, http.StatusNotFound, callFeedback(db, me, "999999", `{"good":true}`))
}

func TestAiFeedbackBadRequest(t *testing.T) {
	db := pkg.NewTestPG(t)
	me := addTestMember(t, db)
	row := addSearchLog(t, db, me)
	for _, body := range []string{`{}`, `{"good":"yes"}`, `not json`} {
		assert.Equal(t, http.StatusBadRequest, callFeedback(db, me, row, body), body)
	}
	assert.Equal(t, http.StatusBadRequest, callFeedback(db, me, "abc", `{"good":true}`))
	assert.False(t, goodOf(t, db, row).Valid)
}

package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsBannedSearchText(t *testing.T) {
	for _, s := range []string{"씨발", "씨 발", "시.발", "ㅅㅂ", "FUCK you", "개새끼야", "fuck하는", "shit이야", "fucking", "shit"} {
		assert.True(t, isBannedSearchText(s), s)
	}
	for _, s := range []string{"아이유", "가시", "Fake Love", "보고싶다", "bts", "Sexy Love", "새끼손가락", "보지 못한", "Wish it", "남자지만", "졸라맨"} {
		assert.False(t, isBannedSearchText(s), s)
	}
}

func seedMembers(t *testing.T, db *sql.DB) {
	for i := 1; i <= 3; i++ {
		_, err := db.Exec(`insert into member(email, provider) values ($1, 'test')`, fmt.Sprintf("m%d@t.com", i))
		require.NoError(t, err)
	}
}

// ago: 분 단위. deleted면 deleted_at도 채운다.
func insLog(t *testing.T, db *sql.DB, member int, text string, minsAgo int, deleted bool) {
	del := "null"
	if deleted {
		del = "now()"
	}
	_, err := db.Exec(fmt.Sprintf(`insert into search_log(member_id, search_text, created_at, deleted_at)
		values ((select member_id from member order by member_id offset $1 limit 1), $2, now() - make_interval(mins => $3), %s)`, del), member-1, text, minsAgo)
	require.NoError(t, err)
}

func TestRecentSearchTexts(t *testing.T) {
	db := pkg.NewTestPG(t)
	ctx := context.Background()

	got, err := recentSearchTexts(ctx, db, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{}, got)

	seedMembers(t, db)
	insLog(t, db, 1, "IU", 60, false)
	insLog(t, db, 2, " iu ", 30, false)
	insLog(t, db, 1, "가시", 10, false)
	insLog(t, db, 1, "가시", 10, false)
	insLog(t, db, 1, "버즈", 8*24*60, false)
	insLog(t, db, 2, "버즈", 8*24*60, false)
	for m := 1; m <= 3; m++ {
		insLog(t, db, m, "씨발", 5, false)
	}
	insLog(t, db, 2, "윤하", 20, false)
	insLog(t, db, 3, "윤하", 20, false)
	insLog(t, db, 1, "윤하", 1, true)

	got, err = recentSearchTexts(ctx, db, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"윤하", "iu"}, got)

	got, err = recentSearchTexts(ctx, db, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"윤하"}, got)
}

func TestLogSearchSkipsEmptyResults(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedMembers(t, db)
	ctx := context.Background()
	count := func() int {
		var n int
		require.NoError(t, db.QueryRow(`select count(*) from search_log`).Scan(&n))
		return n
	}
	var id int64
	require.NoError(t, db.QueryRow(`select member_id from member limit 1`).Scan(&id))

	require.NoError(t, logSearch(ctx, db, id, "없는곡", 0))
	assert.Equal(t, 0, count())
	require.NoError(t, logSearch(ctx, db, id, "아이유", 3))
	assert.Equal(t, 1, count())
}

func TestGetLatestSearchApiClampsSize(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedMembers(t, db)
	for i := 0; i < 25; i++ {
		insLog(t, db, 2, fmt.Sprintf("곡%02d", i), i+1, false)
		insLog(t, db, 3, fmt.Sprintf("곡%02d", i), i+1, false)
	}
	call := func(q string) (int, int) {
		c, rec := pkg.NewTestGinContext("GET", "/v1/recent/search"+q, "")
		GetLatestSearchApi(db)(c)
		var body struct{ Data []string }
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, len(body.Data)
	}
	code, n := call("?size=100")
	assert.Equal(t, 200, code)
	assert.Equal(t, 20, n)
	code, n = call("?size=0")
	assert.Equal(t, 200, code)
	assert.Equal(t, 1, n)
	code, _ = call("?size=abc")
	assert.Equal(t, 400, code)
}

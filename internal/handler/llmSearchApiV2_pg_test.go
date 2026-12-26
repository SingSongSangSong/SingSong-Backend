package handler

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 이 목록은 한국어 앱만 보여 준다. 외국어 질문이 섞이면 안 된다.
func TestRecentQuestionsKoreanOnly(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedMembers(t, db)
	ins := func(text string, minsAgo int) {
		_, err := db.Exec(`insert into llm_search_log(member_id, search_text, created_at)
			values ((select min(member_id) from member), $1, now() - make_interval(mins => $2))`, text, minsAgo)
		require.NoError(t, err)
	}
	ins("비 오는 날 노래", 60)
	ins("BTS 신나는 노래", 50)
	for i := 0; i < 15; i++ { // 최근 15개가 모두 외국어여도 한국어 질문이 나와야 한다
		ins([]string{"Upbeat K-pop girl group songs", "เพลง K-pop สนุกๆ", "欢快的女团歌曲"}[i%3], i)
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/", nil)
	GetSearchResultsForLLMV2(db)(c)

	var body struct{ Data SearchResultForLLMResponse }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.ElementsMatch(t, []string{"비 오는 날 노래", "BTS 신나는 노래"}, body.Data.SearchTexts)
}

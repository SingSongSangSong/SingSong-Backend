package router_test

import (
	"SingSong-Server/router"
	"testing"

	"github.com/stretchr/testify/require"
)

// 어떤 앱 버전도 부르지 않아 지운 API. 요청 대신 등록 목록을 본다:
// /api/v1/comment/my는 지운 뒤에도 남는 /api/v1/comment/:songId에 걸리기 때문이다.
func TestRemovedRoutesAreGone(t *testing.T) {
	r := router.SetupRouter(nil, nil, nil, nil, nil, nil)
	registered := map[string]bool{}
	for _, ri := range r.Routes() {
		registered[ri.Method+" "+ri.Path] = true
	}
	removed := []string{
		"GET /api/v1/tags", "GET /api/v2/tags", "GET /api/v3/tags",
		"GET /api/v1/search/:searchKeyword", "GET /api/v1/search/artist-name", "GET /api/v1/search/song-name",
		"GET /api/v1/search/song-number", "GET /api/v1/search/posts",
		"GET /api/v2/songs/:songId/comments", "GET /api/v3/songs/:songId/comments",
		"GET /api/v1/songs/:songId/comments/hot", "GET /api/v1/comment/my", "GET /api/v2/posts/:postId/comments",
		"GET /api/v1/recommend/recommendation/ai", "GET /api/v1/recommend/recommendation/:pageId",
		"POST /api/v1/recommend/recommendation/llm", "POST /api/v1/recommend/recommendation/langchainAgent",
		"POST /api/v1/recommend/recommendation/functionCalling", "GET /api/v1/recommend/recommendation/searchLog",
		"POST /api/v1/member/login", "GET /api/v1/songs/:songId/link",
		"POST /api/v1/record/song", "GET /api/v1/record/list",
		"GET /api/v1/record/:songRecordingId/my", "DELETE /api/v1/record/:songRecordingId/my",
	}
	for _, k := range removed {
		require.False(t, registered[k], "지운 라우트가 아직 있다: %s", k)
	}
	for _, k := range []string{
		"GET /api/v4/tags", "GET /api/v2/search/:searchKeyword", "GET /api/v1/comment/:songId",
		"POST /api/v2/recommend/recommendation/functionCallingWithTypes",
	} {
		require.True(t, registered[k], "남아야 할 라우트가 없다: %s", k)
	}
}

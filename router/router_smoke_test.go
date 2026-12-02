package router_test

import (
	"SingSong-Server/conf"
	"SingSong-Server/internal/handler"
	"SingSong-Server/internal/pkg"
	"SingSong-Server/router"
	"context"
	"database/sql"
	"encoding/json"
	firebase "firebase.google.com/go/v4"
	"google.golang.org/api/option"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func init() {
	loc, err := time.LoadLocation("Asia/Seoul") // main.go와 같게
	if err != nil {
		panic(err)
	}
	time.Local = loc
}

type smokeReq struct {
	method, path, body string
	skip               string                          // 비어있지 않으면 건너뜀(사유)
	needsRows          bool                            // 특정 행(곡/글/댓글 1번)이 필요한 요청: Seeded에서만 실행
	list               bool                            // 200이면 data가 null이 아니어야 한다
	check              func(t *testing.T, data []byte) // 200일 때만 실행
}

var kw = url.QueryEscape("노래")

// 앱 1.5.8이 호출하는 API. 쓰기 요청은 읽기 뒤에, 삭제는 맨 뒤에 둔다.
var smokeReqs = []smokeReq{
	{method: "GET", path: "/api/v1/version/", list: true},
	{method: "POST", path: "/api/v1/version/check", body: `{"platform":"ios"}`},
	{method: "GET", path: "/api/v4/tags", list: true},
	{method: "POST", path: "/api/v1/recommend/home", body: `{"tags":["비도오고 그래서..","두근두근 듀엣송"]}`, list: true,
		skip: "nil pinecone이 고루틴 안에서 패닉해 테스트 프로세스가 죽는다(recover 불가). pinecone 제거 태스크 후 skip 해제"},
	{method: "POST", path: "/api/v1/recommend/refresh", body: `{"tag":"비도오고 그래서.."}`, list: true},
	{method: "POST", path: "/api/v2/recommend/refresh", body: `{"tag":"발라드송","page":1}`},
	{method: "GET", path: "/api/v2/recommend/recommendation/1"},
	{method: "POST", path: "/api/v2/recommend/recommendation/functionCallingWithTypes", body: `{"userInput":"신나는 노래"}`},
	{method: "GET", path: "/api/v2/recommend/recommendation/searchLog"},
	{method: "GET", path: "/api/v1/songs/1"},
	{method: "GET", path: "/api/v1/songs/1/reviews"},
	{needsRows: true, method: "PUT", path: "/api/v1/songs/1/reviews", body: `{"songReviewOptionId":1}`},
	{method: "GET", path: "/api/v1/songs/1/related"},
	{method: "GET", path: "/api/v1/songs/new", list: true},
	{method: "GET", path: "/api/v1/song-review-options", list: true},
	{method: "GET", path: "/api/v2/search/" + kw + "?page=1&size=10", list: true},
	{method: "GET", path: "/api/v2/search/song-name?keyword=" + kw + "&page=1&size=10", list: true},
	{method: "GET", path: "/api/v2/search/artist-name?keyword=" + url.QueryEscape("가수") + "&page=1&size=10", list: true},
	{method: "GET", path: "/api/v2/search/song-number?keyword=1001&page=1&size=10", list: true},
	{method: "GET", path: "/api/v1/chart", list: true},
	{method: "GET", path: "/api/v2/chart", list: true},
	{method: "GET", path: "/api/v1/keep", list: true},
	{needsRows: true, method: "POST", path: "/api/v1/keep", body: `{"songId":[5,6]}`},
	{method: "GET", path: "/api/v1/keep/story", list: true},
	{method: "GET", path: "/api/v1/keep/1", list: true},
	{needsRows: true, method: "POST", path: "/api/v1/keep/1/like"},
	{needsRows: true, method: "POST", path: "/api/v1/keep/1/subscribe"},
	{method: "GET", path: "/api/v1/keep/subscribe", list: true},
	{method: "GET", path: "/api/v2/keep", list: true},
	{needsRows: true, method: "DELETE", path: "/api/v1/keep", body: `{"songIds":[5]}`},
	{needsRows: true, method: "POST", path: "/api/v1/comment", body: `{"songId":1,"content":"hi","parentCommentId":0,"isRecomment":false}`},
	{method: "GET", path: "/api/v1/comment/1", list: true},
	{method: "GET", path: "/api/v1/comment/latest", list: true},
	{method: "GET", path: "/api/v1/comment/recomment/1", list: true},
	{needsRows: true, method: "POST", path: "/api/v1/comment/1/like"},
	{needsRows: true, method: "POST", path: "/api/v1/comment/report", body: `{"commentId":1,"reason":"spam","subjectMemberId":2}`},
	{method: "GET", path: "/api/v1/recent/comment", list: true},
	{method: "GET", path: "/api/v1/recent/keep", list: true},
	{method: "GET", path: "/api/v1/recent/search", list: true},
	{method: "GET", path: "/api/v1/posts", list: true},
	{needsRows: true, method: "POST", path: "/api/v1/posts", body: `{"title":"새 글","content":"본문","songIds":[1,2]}`},
	{method: "GET", path: "/api/v1/posts/1", check: requireSeoulTime},
	{needsRows: true, method: "POST", path: "/api/v1/posts/1/likes"},
	{needsRows: true, method: "POST", path: "/api/v1/posts/1/reports", body: `{"reason":"spam","subjectMemberId":2}`},
	{method: "GET", path: "/api/v1/posts/1/comments", list: true},
	{needsRows: true, method: "POST", path: "/api/v1/posts/comments", body: `{"postId":1,"content":"댓글","songIds":[1],"parentCommentId":0,"isRecomment":false}`},
	{method: "GET", path: "/api/v1/posts/comments/1/recomments", list: true},
	{needsRows: true, method: "POST", path: "/api/v1/posts/comments/1/like"},
	{needsRows: true, method: "POST", path: "/api/v1/posts/comments/report", body: `{"postCommentId":1,"reason":"spam","subjectMemberId":2}`},
	{method: "GET", path: "/api/v1/member"},
	{method: "PATCH", path: "/api/v1/member/nickname", body: `{"nickname":"newnick"}`},
	{method: "POST", path: "/api/v1/blacklist", body: `{"memberId":2}`},
	{method: "GET", path: "/api/v1/blacklist", list: true},
	{needsRows: true, method: "DELETE", path: "/api/v1/posts/1"},
}

// 시각 필드가 +09:00으로 직렬화되는지(time.Local이 KST인지) 확인한다.
func requireSeoulTime(t *testing.T, data []byte) {
	var d struct{ CreatedAt string }
	require.NoError(t, json.Unmarshal(data, &d))
	require.True(t, strings.HasSuffix(d.CreatedAt, "+09:00"), "createdAt=%q", d.CreatedAt)
}

// 토큰은 conf가 init에서 읽은 SECRET_KEY로 서명한다. middleware도 같은 값을 init에서 캡처하므로 일치한다.
func memberToken(t *testing.T, memberId int64) string {
	claims := handler.Claims{MemberId: memberId, Gender: "MALE", BirthYear: "1998"}
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(conf.AuthConfigInstance.SECRET_KEY))
	require.NoError(t, err)
	return s
}

func runSmoke(t *testing.T, db *sql.DB, rdb *redis.Client, seeded bool) {
	// firebase를 nil로 두면 알림 고루틴(좋아요/댓글)이 nil 역참조로 테스트 프로세스 전체를 죽인다(recover 불가).
	// 그래서 인증 없는 빈 앱을 넘긴다. Messaging()은 에러를 반환하고 핸들러는 로그만 남긴다.
	fbApp, err := firebase.NewApp(context.Background(), nil, option.WithoutAuthentication())
	require.NoError(t, err)
	r := router.SetupRouter(db, rdb, nil, nil, fbApp, nil)
	token := memberToken(t, 1)
	for _, q := range smokeReqs {
		if q.needsRows && !seeded {
			continue
		}
		t.Run(q.method+" "+q.path, func(t *testing.T) {
			if q.skip != "" {
				t.Skip(q.skip)
			}
			req := httptest.NewRequest(q.method, q.path, strings.NewReader(q.body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			require.Less(t, rec.Code, http.StatusInternalServerError, "status=%d body=%s", rec.Code, rec.Body.String())
			if rec.Code != http.StatusOK {
				return
			}
			var resp struct {
				Data json.RawMessage `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
			if q.list {
				require.NotEqual(t, "null", string(resp.Data), "data is null")
			}
			if q.check != nil {
				q.check(t, resp.Data)
			}
		})
	}
}

func TestSmokeEmptyDB(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	seedBase(t, db)
	runSmoke(t, db, rdb, false)
}

func TestSmokeSeeded(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	seedAll(t, db)
	runSmoke(t, db, rdb, true)
}

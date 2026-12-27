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

	"github.com/golang-jwt/jwt/v4"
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
	want200            bool                            // AI 의존 엔드포인트가 비활성 의존성에서 200이어야 함
	check              func(t *testing.T, data []byte) // 200일 때만 실행
}

var kw = url.QueryEscape("노래")

// 앱 1.5.8이 호출하는 API. 쓰기 요청은 읽기 뒤에, 삭제는 맨 뒤에 둔다.
var smokeReqs = []smokeReq{
	{method: "GET", path: "/api/v1/version/", list: true},
	{method: "POST", path: "/api/v1/version/check", body: `{"platform":"ios"}`},
	{method: "GET", path: "/api/v4/tags", list: true},
	// "잠깐! 쉬어가실게요~"는 ballads 컬럼으로 대체된다(시드에 ballads 25곡). 응답은 요청 태그 순서.
	{method: "POST", path: "/api/v1/recommend/home", body: `{"tags":["잠깐! 쉬어가실게요~","두근두근 듀엣송"]}`, list: true, check: requireHomeFallback},
	{method: "POST", path: "/api/v1/recommend/refresh", body: `{"tag":"비도오고 그래서.."}`, list: true},
	{method: "GET", path: "/api/v1/recommend/sing-now", list: true},
	{method: "GET", path: "/api/v1/recommend/popular-sung", list: true},
	{method: "GET", path: "/api/v1/quiz/today/ranking", want200: true},
	{method: "GET", path: "/api/v1/worldcup/themes", list: true},
	{method: "GET", path: "/api/v1/playlists/weekly", list: true},
	{method: "POST", path: "/api/v2/recommend/refresh", body: `{"tag":"발라드송","page":1}`},
	{method: "GET", path: "/api/v2/recommend/recommendation/1", want200: true},
	{method: "GET", path: "/api/v2/songs/1/related", want200: true},
	{method: "POST", path: "/api/v2/recommend/recommendation/functionCallingWithTypes", body: `{"userInput":"신나는 노래"}`, list: true},
	{method: "GET", path: "/api/v2/recommend/recommendation/searchLog"},
	{method: "PUT", path: "/api/v2/recommend/recommendation/searchLog/1/feedback", body: `{"good":true}`},
	{method: "GET", path: "/api/v1/pick?genre=ballad&gender=any", list: true},
	{method: "GET", path: "/api/v1/me/card", want200: true},
	{method: "GET", path: "/api/v1/songs/1"},
	// /songs/unknown must reach ListUnknown (200 + array), not GetSongInfo (400 for a non-numeric id)
	{method: "GET", path: "/api/v1/songs/unknown", want200: true, list: true},
	{method: "GET", path: "/api/v1/songs/sung", want200: true, list: true},
	{method: "GET", path: "/api/v1/songs/1/reviews"},
	{needsRows: true, method: "PUT", path: "/api/v1/songs/1/reviews", body: `{"songReviewOptionId":1}`},
	{method: "GET", path: "/api/v1/songs/1/related", check: requireRelated},
	{method: "GET", path: "/api/v1/songs/new", list: true},
	{method: "GET", path: "/api/v1/song-review-options", list: true},
	{method: "GET", path: "/api/v2/search/" + kw + "?page=1&size=10", list: true},
	{method: "GET", path: "/api/v2/search/song-name?keyword=" + kw + "&page=1&size=10", list: true},
	{method: "GET", path: "/api/v2/search/artist-name?keyword=" + url.QueryEscape("가수") + "&page=1&size=10", list: true},
	{method: "GET", path: "/api/v2/search/song-number?keyword=1001&page=1&size=10", list: true},
	{method: "GET", path: "/api/v1/chart", list: true},
	{method: "GET", path: "/api/v2/chart", list: true},
	{method: "GET", path: "/api/v1/keep", list: true},
	{needsRows: true, method: "POST", path: "/api/v1/songs/1/unknown"},
	{needsRows: true, method: "DELETE", path: "/api/v1/songs/1/unknown"},
	{needsRows: true, method: "PUT", path: "/api/v1/songs/1/my-key", body: `{"key":-2}`},
	{needsRows: true, method: "POST", path: "/api/v1/songs/sung", body: `{"songIds":[1]}`},
	{method: "DELETE", path: "/api/v1/songs/sung/1"},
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
	{method: "GET", path: "/api/v1/rooms/mine", want200: true},
	{method: "POST", path: "/api/v1/rooms", body: `{"name":"나"}`, want200: true},
	{needsRows: true, method: "DELETE", path: "/api/v1/posts/1"},
}

// 벡터 DB 없이 태그 컬럼으로 채운 홈 응답: 첫 태그는 20곡, 나머지 시드에 없는 태그는 빈 배열(null 아님).
func requireHomeFallback(t *testing.T, data []byte) {
	var d []struct{ Songs []json.RawMessage }
	require.NoError(t, json.Unmarshal(data, &d))
	require.Len(t, d, 2)
	require.NotNil(t, d[1].Songs)
	if len(d[0].Songs) > 0 { // Seeded
		require.Len(t, d[0].Songs, 20)
	}
}

func requireRelated(t *testing.T, data []byte) {
	var d struct {
		Songs    []json.RawMessage
		NextPage int
	}
	require.NoError(t, json.Unmarshal(data, &d))
	require.NotNil(t, d.Songs)
	require.Contains(t, []int{1, 2}, d.NextPage)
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

func runSmoke(t *testing.T, db *sql.DB, rdb *redis.Client, seeded bool, fbApp *firebase.App) {
	// main과 같은 배선
	r := router.SetupRouter(db, rdb, fbApp)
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
			if q.want200 {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			}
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

// 인증 없는 빈 firebase 앱: Messaging()은 에러를 반환하고 핸들러는 로그만 남긴다.
func anonFirebase(t *testing.T) *firebase.App {
	app, err := firebase.NewApp(context.Background(), nil, option.WithoutAuthentication())
	require.NoError(t, err)
	return app
}

func TestSmokeEmptyDB(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	seedBase(t, db)
	runSmoke(t, db, rdb, false, anonFirebase(t))
}

func TestSmokeSeeded(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	seedAll(t, db)
	runSmoke(t, db, rdb, true, anonFirebase(t))
}

// firebase 초기화가 실패해 nil인 운영 상황. 푸시 고루틴이 패닉하면 프로세스가 죽으므로(recover 불가)
// 고루틴이 돌 시간을 준 뒤 테스트가 살아 있는지로 확인한다.
func TestSmokeSeededNilFirebase(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	seedAll(t, db)
	runSmoke(t, db, rdb, true, nil)
	time.Sleep(500 * time.Millisecond)
}

// 인증 없이 DB·Redis 연결을 확인한다. 응답은 {"data":..} 래퍼 없이 {"status":"ok"}.
func TestSmokeHealth(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	r := router.SetupRouter(db, rdb, nil)
	t.Run("GET /health", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", "/health", nil))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.JSONEq(t, `{"status":"ok"}`, rec.Body.String())
	})
}

// gin must send GET /songs/unknown to ListUnknown, not to GetSongInfo (:songId); needs no Redis.
func TestRouteSongsUnknown(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedBase(t, db)
	r := router.SetupRouter(db, nil, nil)
	req := httptest.NewRequest("GET", "/api/v1/songs/unknown", nil)
	req.Header.Set("Authorization", "Bearer "+memberToken(t, 1))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"data":[]}`, strings.ReplaceAll(rec.Body.String(), `"message":"success",`, ""))
}

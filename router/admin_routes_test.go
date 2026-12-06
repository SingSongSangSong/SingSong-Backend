package router_test

import (
	"SingSong-Server/conf"
	"SingSong-Server/router"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// 관리용 쓰기 API는 X-Admin-Token 없이는 핸들러까지 가지 않는다(DB가 nil이라 핸들러에 닿으면 403이 아니다).
func TestAdminRoutesNeedAdminToken(t *testing.T) {
	old := conf.AuthConfigInstance.ADMIN_TOKEN
	conf.AuthConfigInstance.ADMIN_TOKEN = "s3cret"
	t.Cleanup(func() { conf.AuthConfigInstance.ADMIN_TOKEN = old })
	r := router.SetupRouter(nil, nil, nil, nil, nil, nil)
	for _, p := range []string{
		"/api/v1/version/update",
		"/api/v1/song-review-options",
		"/api/v1/notifications/announcements",
		"/api/v1/notifications/test",
	} {
		t.Run(p, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", p, strings.NewReader(`{}`))
			req.Header.Set("X-Admin-Token", "wrong")
			r.ServeHTTP(rec, req)
			require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
		})
	}
}

package router

import (
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"

	"github.com/getsentry/sentry-go"
	sentrygin "github.com/getsentry/sentry-go/gin"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type captured struct{ events []*sentry.Event }

func (c *captured) Flush(time.Duration) bool       { return true }
func (c *captured) Configure(sentry.ClientOptions) {}
func (c *captured) SendEvent(e *sentry.Event)      { c.events = append(c.events, e) }

// 친구가 쓴 검색어·별명과 IP는 오류 기록에도 남지 않는다. 다른 API의 본문은 그대로 남는다.
func TestSentryDropsFriendInput(t *testing.T) {
	got := &captured{}
	opts := sentryOptions()
	opts.Dsn, opts.Transport = "https://key@example.invalid/1", got
	require.NoError(t, sentry.Init(opts))
	t.Cleanup(func() { _ = sentry.Init(sentry.ClientOptions{}) })
	r := gin.New()
	r.Use(sentrygin.New(sentrygin.Options{}))
	fail := func(c *gin.Context) {
		_, _ = io.ReadAll(c.Request.Body)
		pkg.SendToSentryWithStack(c, errors.New("boom"))
	}
	r.POST("/api/room/:code/songs", fail)
	r.POST("/api/v1/other", fail)
	for _, path := range []string{"/api/room/ABC234/songs", "/api/v1/other"} {
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"q":"비밀검색어"}`))
		req.Header.Set("CF-Connecting-IP", "203.0.113.9")
		r.ServeHTTP(httptest.NewRecorder(), req)
	}
	require.Len(t, got.events, 2)
	require.Empty(t, got.events[0].Request.Data)
	require.Contains(t, got.events[1].Request.Data, "비밀검색어")
	for _, e := range got.events {
		for k, v := range e.Request.Headers {
			require.NotContains(t, v, "203.0.113.9", k)
		}
	}
}

package middleware_test

import (
	"SingSong-Server/middleware"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAdminMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name, token, header string
		want                int
	}{
		{"토큰 설정 안 됨이면 늘 막는다", "", "", http.StatusForbidden},
		{"토큰 설정 안 됨이면 아무 값도 막는다", "", "x", http.StatusForbidden},
		{"헤더 없음", "s3cret", "", http.StatusForbidden},
		{"틀린 값", "s3cret", "s3cre", http.StatusForbidden},
		{"맞는 값", "s3cret", "s3cret", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.POST("/x", middleware.AdminMiddleware(tc.token), func(c *gin.Context) { c.Status(http.StatusOK) })
			req := httptest.NewRequest(http.MethodPost, "/x", nil)
			if tc.header != "" {
				req.Header.Set("X-Admin-Token", tc.header)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.want, w.Code)
		})
	}
}

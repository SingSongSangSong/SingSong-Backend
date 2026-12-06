package middleware

import (
	"SingSong-Server/internal/pkg"
	"crypto/subtle"
	"net/http"

	"github.com/gin-gonic/gin"
)

// AdminMiddleware는 X-Admin-Token 헤더가 token과 같을 때만 통과시킨다. token이 비어 있으면 늘 막는다.
func AdminMiddleware(token string) gin.HandlerFunc {
	return func(c *gin.Context) {
		got := c.GetHeader("X-Admin-Token")
		if token == "" || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			pkg.BaseResponse(c, http.StatusForbidden, "error - admin only", nil)
			c.Abort()
			return
		}
		c.Next()
	}
}

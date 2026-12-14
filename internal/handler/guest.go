package handler

import (
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"net/http"

	"github.com/gin-gonic/gin"
)

// rejectGuest: 게스트(provider Anonymous)는 댓글·글을 쓸 수 없다. 막았으면 true.
func rejectGuest(c *gin.Context, m *models.Member) bool {
	if m.Provider != "Anonymous" {
		return false
	}
	pkg.BaseResponse(c, http.StatusForbidden, "error - guest cannot write", nil)
	return true
}

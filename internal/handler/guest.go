package handler

import (
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
)

// rejectGuest: 게스트(provider Anonymous)는 댓글·글을 쓸 수 없다. 막았으면 true.
func rejectGuest(c *gin.Context, m *models.Member) bool {
	if m.Provider != "Anonymous" {
		return false
	}
	pkg.BaseResponse(c, http.StatusForbidden, "error - guest cannot write", nil)
	return true
}

// rejectGuestID: c의 memberId로 회원을 읽어 rejectGuest를 건다. 응답을 이미 썼으면 true.
func rejectGuestID(c *gin.Context, db *sql.DB) bool {
	memberId, exists := c.Get("memberId")
	if !exists {
		pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
		return true
	}
	member, err := models.Members(qm.Where("member_id = ?", memberId.(int64))).One(c.Request.Context(), db)
	if errors.Is(err, sql.ErrNoRows) {
		pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid member", nil)
		return true
	}
	if err != nil {
		pkg.SendToSentryWithStack(c, err)
		pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
		return true
	}
	return rejectGuest(c, member)
}

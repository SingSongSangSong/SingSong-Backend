package handler

import (
	"SingSong-Server/internal/pkg"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGuestCannotWrite(t *testing.T) {
	db := pkg.NewTestPG(t)
	guest := insMember(t, db, "g@t.com", "Anonymous", "Anonymous")
	writer := insMember(t, db, "w@t.com", "KAKAO", "글쓴이")
	song := insSong(t, db)
	var post int64
	require.NoError(t, db.QueryRow(`insert into post(board_id, member_id, title, likes) values (1, $1, '제목', 0) returning post_id`, writer).Scan(&post))

	for _, tc := range []struct {
		name, table, body string
		h                 gin.HandlerFunc
	}{
		{"song comment", "comment", fmt.Sprintf(`{"songId":%d,"content":"게스트 댓글입니다"}`, song), CommentOnSong(db, nil)},
		{"post", "post where member_id = $1", `{"title":"게스트 글","content":"내용입니다"}`, CreatePost(db)},
		{"post comment", "post_comment", fmt.Sprintf(`{"postId":%d,"content":"게스트 댓글입니다"}`, post), CommentOnPost(db, nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w := pkg.NewTestGinContext("POST", "/", tc.body)
			c.Set("memberId", guest)
			tc.h(c)

			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "guest cannot write")
			var n int
			q := "select count(*) from " + tc.table
			if tc.table == "post where member_id = $1" {
				require.NoError(t, db.QueryRow(q, guest).Scan(&n))
			} else {
				require.NoError(t, db.QueryRow(q).Scan(&n))
			}
			assert.Equal(t, 0, n)
		})
	}
}

func TestMemberCanStillComment(t *testing.T) {
	db := pkg.NewTestPG(t)
	member := insMember(t, db, "m@t.com", "KAKAO", "가수왕")
	song := insSong(t, db)

	c, w := pkg.NewTestGinContext("POST", "/", fmt.Sprintf(`{"songId":%d,"content":"노래방 필수곡이에요"}`, song))
	c.Set("memberId", member)
	CommentOnSong(db, nil)(c)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from comment`).Scan(&n))
	assert.Equal(t, 1, n)
}

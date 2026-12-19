package handler

import (
	"SingSong-Server/internal/pkg"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListPostsHotSort(t *testing.T) {
	db := pkg.NewTestPG(t)
	viewer := insMember(t, db, "v@t.com", "KAKAO", "보는이")
	writer := insMember(t, db, "w@t.com", "KAKAO", "글쓴이")
	add := func(title string, likes int) {
		_, err := db.Exec(`insert into post(board_id, member_id, title, likes) values (1, $1, $2, $3)`, writer, title, likes)
		require.NoError(t, err)
	}
	add("조용", 1)
	add("인기", 9)
	add("중간", 5)
	add("최신", 0)

	var lastCursor int64
	titles := func(q string) []string {
		c, rec := pkg.NewTestGinContext("GET", "/posts?"+q, "")
		c.Set("memberId", viewer)
		ListPosts(db)(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var out struct {
			Data struct {
				Posts      []struct{ Title string }
				LastCursor int64
			}
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		lastCursor = out.Data.LastCursor
		var ts []string
		for _, p := range out.Data.Posts {
			ts = append(ts, p.Title)
		}
		return ts
	}
	assert.Equal(t, []string{"인기", "중간", "조용"}, titles("sort=hot&size=3"))
	assert.Zero(t, lastCursor, "hot has no next page: post_id cursor would skip/repeat")
	assert.Equal(t, []string{"인기", "중간", "조용"}, titles("sort=hot&size=3&cursor=2"), "cursor ignored for hot")
	assert.Equal(t, []string{"최신", "중간", "인기"}, titles("size=3"))
}

package handler

import (
	"SingSong-Server/internal/db/models"
	"github.com/volatiletech/null/v8"
	"time"
)

type PostCommentV2Response struct {
	PostCommentId       int64                   `json:"postCommentId"`
	Content             string                  `json:"content"`
	IsRecomment         bool                    `json:"isRecomment"`
	ParentPostCommentId int64                   `json:"parentPostCommentId"`
	PostId              int64                   `json:"postId"`
	MemberId            int64                   `json:"memberId"`
	Nickname            string                  `json:"nickname"`
	CreatedAt           time.Time               `json:"createdAt"`
	Likes               int                     `json:"likes"`
	IsLiked             bool                    `json:"isLiked"`
	SongOnPostComment   []SongOnPost            `json:"songOnPostComment"`
	PostRecommentCount  int                     `json:"postRecommentsCount"`
	PostRecomments      []PostCommentV2Response `json:"postRecomments"`
}

// PostCommentV2WithCounts 구조체 정의
type PostCommentV2WithCounts struct {
	models.PostComment             // PostComment 구조체
	NickName           null.String // 닉네임
	ReplyCount         int         // 대댓글 수
	SongInfoIds        null.String // 노래 정보 ID
}

package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"net/http"
)

// Home 추천
type songHomeResponse struct {
	SongNumber int    `json:"songNumber"`
	SongName   string `json:"songName"`
	SingerName string `json:"singerName"`
	SongInfoId int64  `json:"songId"`
	Album      string `json:"album"`
	IsMr       bool   `json:"isMr"`
	IsLive     bool   `json:"isLive"`
	MelonLink  string `json:"melonLink"`
}

type homeRequest struct {
	Tags []string `json:"tags"`
}

type homeResponse struct {
	Tag   string             `json:"tag"`
	Songs []songHomeResponse `json:"songs"`
}

// HomeRecommendation godoc
// @Summary      노래 추천 by 태그
// @Description  태그에 해당하는 노래를 추천합니다.
// @Tags         Recommendation
// @Accept       json
// @Produce      json
// @Param        songs   body      homeRequest  true  "태그 목록"
// @Success      200 {object} pkg.BaseResponseStruct{data=[]homeResponse} "성공"
// @Router       /v1/recommend/home [post]
func HomeRecommendation(db *sql.DB, redisClient *redis.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		request := &homeRequest{}
		if err := c.ShouldBindJSON(&request); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		// 한국어 태그가 들어오면 영어태그로 할당합니다
		englishTags, err := MapTagsKoreanToEnglish(request.Tags)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		// 태그 컬럼 인기순 상위 20곡
		var memberId int64
		if v, ok := c.Get("memberId"); ok {
			memberId, _ = v.(int64)
		}
		responses := make([]homeResponse, 0, len(englishTags))
		for i, tag := range englishTags {
			songs, err := querySongsByTag(c.Request.Context(), db, memberId, englishTagToColumn[tag], 20, 0, songFilter{})
			if err != nil {
				pkg.SendToSentryWithStack(c, err)
				pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
				return
			}
			res := homeResponse{Tag: request.Tags[i], Songs: make([]songHomeResponse, 0, len(songs))}
			for _, s := range songs {
				res.Songs = append(res.Songs, songHomeResponse{
					SongNumber: s.SongNumber, SongName: s.SongName, SingerName: s.SingerName,
					SongInfoId: s.SongInfoId, Album: s.Album, IsMr: s.IsMr, IsLive: s.IsLive, MelonLink: s.MelonLink,
				})
			}
			responses = append(responses, res)
		}
		pkg.BaseResponse(c, http.StatusOK, "ok", responses)
	}
}

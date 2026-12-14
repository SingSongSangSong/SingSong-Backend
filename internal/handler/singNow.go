package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"math/rand"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

type SingNowResponse struct {
	Songs      []AiSongResponse `json:"songs"`
	NeedsTaste bool             `json:"needsTaste"`
}

// SingNow godoc
// @Summary      지금 부르기 좋은 노래
// @Description  저장된 취향 태그(최대 3개)로 최대 20곡을 반환합니다. 태그가 없거나 비회원이면 needsTaste가 true입니다.
// @Tags         Recommendation
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=SingNowResponse} "성공"
// @Router       /v1/recommend/sing-now [get]
// @Security BearerAuth
func SingNow(db *sql.DB, deps airec.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		needsTaste := func() {
			pkg.BaseResponse(c, http.StatusOK, "success", SingNowResponse{Songs: []AiSongResponse{}, NeedsTaste: true})
		}
		id, _ := c.Get("memberId")
		memberId, _ := id.(int64)
		if memberId <= 0 {
			needsTaste()
			return
		}
		pref, ok, err := airec.LoadPref(c.Request.Context(), db, memberId)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		if !ok || len(pref.Tags) == 0 {
			needsTaste()
			return
		}

		g, _ := c.Get("gender")
		gs, _ := g.(string)
		b, _ := c.Get("birthYear")
		bs, _ := b.(string)
		year, _ := strconv.Atoi(bs) // 0 = unknown
		d := deps
		d.Rand = rand.New(rand.NewSource(time.Now().UnixNano())) // *rand.Rand is not goroutine-safe
		res, err := airec.RecommendTags(c.Request.Context(), d, airec.User{MemberID: memberId, Gender: gs, BirthYear: year}, pref.Tags)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		songs, err := fillAiSongs(c.Request.Context(), db, memberId, res.Songs)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", SingNowResponse{Songs: songs})
	}
}

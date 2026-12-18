package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"math/rand"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type SingNowResponse struct {
	Songs      []AiSongResponse `json:"songs"`
	NeedsTaste bool             `json:"needsTaste"`
	Basis      string           `json:"basis"` // 앱이 그대로 보여 주는 기준 줄, 예 "발라드·이별 · 남자 노래 · 보관한 곡 포함"
}

// singNowBasis names what the list was built from: taste tags, the sing gender filter, and whether the app mixes in keeps.
func singNowBasis(ctx context.Context, db *sql.DB, memberId int64, pref airec.Pref, tokenGender string) (string, error) {
	labels := make([]string, len(pref.Tags))
	for i, t := range pref.Tags {
		labels[i] = airec.TagLabel[t]
	}
	parts := []string{strings.Join(labels, "·")}
	if w := map[string]string{"male": "남자 노래", "female": "여자 노래"}[pref.EffectiveSingGender(tokenGender)]; w != "" {
		parts = append(parts, w)
	}
	var kept bool
	if err := db.QueryRowContext(ctx, `select exists (select 1 from keep_song ks join keep_list kl on kl.keep_list_id = ks.keep_list_id
		where kl.member_id = $1 and kl.deleted_at is null and ks.deleted_at is null)`, memberId).Scan(&kept); err != nil {
		return "", err
	}
	if kept {
		parts = append(parts, "보관한 곡 포함")
	}
	return strings.Join(parts, " · "), nil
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
		unknown, err := unknownSongIDs(c.Request.Context(), db, memberId)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		// RecommendTags returns a fixed 20, so a "몰라요" song can leave the list one short
		res.Songs = slices.DeleteFunc(res.Songs, func(s airec.Scored) bool { return slices.Contains(unknown, s.SongInfoID) })
		songs, err := fillAiSongs(c.Request.Context(), db, memberId, res.Songs)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		basis, err := singNowBasis(c.Request.Context(), db, memberId, pref, gs)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", SingNowResponse{Songs: songs, Basis: basis})
	}
}

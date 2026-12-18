package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

// The one place the home "요즘 많이 부르고 담은 노래" thresholds live.
const (
	popularDays      = 30
	popularMinPeople = 2 // a song needs this many different members
	popularMinSongs  = 5 // fewer qualifying songs → empty list, the app hides the section
	popularLimit     = 10
)

type PopularSungResponse struct {
	Songs []AiSongResponse `json:"songs"`
}

// popularSongIDs ranks songs by the summed SING/KEEP scores of real members (sample accounts excluded).
// shortcut: scans member_action of the window on every call, fine at today's volume; cache in Redis when home traffic grows.
func popularSongIDs(ctx context.Context, db *sql.DB) ([]int64, error) {
	ids, err := idQuery(ctx, db, fmt.Sprintf(`select a.song_info_id
		from member_action a
		join member m on m.member_id = a.member_id and m.deleted_at is null and m.provider <> 'SAMPLE'
		join song_info si on si.song_info_id = a.song_info_id and si.deleted_at is null
		where a.action_type in ('SING', 'KEEP') and a.deleted_at is null and a.created_at > now() - interval '%d days'
		group by a.song_info_id
		having count(distinct a.member_id) >= %d
		order by sum(a.action_score) desc, count(distinct a.member_id) desc, a.song_info_id
		limit %d`, popularDays, popularMinPeople, popularLimit))
	if err != nil || len(ids) < popularMinSongs {
		return []int64{}, err
	}
	return ids, nil
}

// PopularSung godoc
// @Summary      요즘 많이 부르고 담은 노래
// @Description  최근 30일 실제 회원의 불렀어요·보관을 모아 최대 10곡. 2명 이상이 고른 곡이 5곡 미만이면 빈 목록입니다.
// @Tags         Recommendation
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=PopularSungResponse} "성공"
// @Router       /v1/recommend/popular-sung [get]
// @Security BearerAuth
func PopularSung(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ids, err := popularSongIDs(c.Request.Context(), db)
		var songs []AiSongResponse
		if err == nil {
			songs, err = fillAiSongs(c.Request.Context(), db, c.GetInt64("memberId"), scoredIDs(ids))
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", PopularSungResponse{Songs: songs})
	}
}

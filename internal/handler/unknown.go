package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// unknownSongIDs returns the songs the member marked "unknown" (몰라요), newest first, distinct.
func unknownSongIDs(ctx context.Context, db *sql.DB, memberID int64) ([]int64, error) {
	if memberID <= 0 {
		return []int64{}, nil
	}
	return idQuery(ctx, db, `select song_info_id from member_action
		where member_id = $1 and action_type = 'UNKNOWN' and deleted_at is null
		group by song_info_id order by max(created_at) desc`, memberID)
}

// unknownParams validates the caller (guests have memberId 0) and the songId; false after writing the error.
func unknownParams(c *gin.Context) (memberID, songID int64, ok bool) {
	memberID = c.GetInt64("memberId")
	if memberID <= 0 {
		pkg.BaseResponse(c, http.StatusUnauthorized, "unauthorized", nil)
		return 0, 0, false
	}
	songID, err := strconv.ParseInt(c.Param("songId"), 10, 64)
	if err != nil {
		pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid songId", nil)
		return 0, 0, false
	}
	return memberID, songID, true
}

// MarkUnknown godoc
// @Summary      몰라요 표시
// @Description  곡을 몰라요로 표시합니다. 이미 표시했으면 그대로 200입니다. 비회원은 401입니다.
// @Tags         Songs
// @Produce      json
// @Param        songId path int true "songId"
// @Router       /v1/songs/{songId}/unknown [post]
// @Security BearerAuth
func MarkUnknown(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID, songID, ok := unknownParams(c)
		if !ok {
			return
		}
		var exists bool
		if err := db.QueryRowContext(c.Request.Context(), `select exists(select 1 from song_info where song_info_id = $1 and deleted_at is null)`, songID).Scan(&exists); err != nil {
			keepListFail(c, err)
			return
		}
		if !exists {
			pkg.BaseResponse(c, http.StatusNotFound, "error - no song", nil)
			return
		}
		// shortcut: not-exists + insert is not atomic (same as SingSong), a simultaneous double tap can write 2 live rows; readers use group by/distinct and DELETE clears all.
		_, err := db.ExecContext(c.Request.Context(), `insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score)
			select m.member_id, m.gender, m.birthyear, $2, 'UNKNOWN', 0 from member m where m.member_id = $1
			and not exists (select 1 from member_action a where a.member_id = $1 and a.song_info_id = $2
				and a.action_type = 'UNKNOWN' and a.deleted_at is null)`, memberID, songID)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songId": songID, "isUnknown": true})
	}
}

// UnmarkUnknown godoc
// @Summary      몰라요 해제
// @Description  몰라요 표시를 지웁니다. 표시가 없어도 200입니다. 비회원은 401입니다.
// @Tags         Songs
// @Produce      json
// @Param        songId path int true "songId"
// @Router       /v1/songs/{songId}/unknown [delete]
// @Security BearerAuth
func UnmarkUnknown(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID, songID, ok := unknownParams(c)
		if !ok {
			return
		}
		_, err := db.ExecContext(c.Request.Context(), `update member_action set deleted_at = now()
			where member_id = $1 and song_info_id = $2 and action_type = 'UNKNOWN' and deleted_at is null`, memberID, songID)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songId": songID, "isUnknown": false})
	}
}

// ListUnknown godoc
// @Summary      몰라요 곡 목록
// @Description  내가 몰라요로 표시한 곡을 최근 순으로 최대 500곡 반환합니다. 비회원은 401입니다.
// @Tags         Songs
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=[]ExploreSong} "성공"
// @Router       /v1/songs/unknown [get]
// @Security BearerAuth
func ListUnknown(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID := c.GetInt64("memberId")
		if memberID <= 0 {
			pkg.BaseResponse(c, http.StatusUnauthorized, "unauthorized", nil)
			return
		}
		ctx := c.Request.Context()
		ids, err := unknownSongIDs(ctx, db, memberID)
		var songs []ExploreSong
		if err == nil {
			sung, serr := sungToday(ctx, db, memberID)
			if serr != nil {
				keepListFail(c, serr)
				return
			}
			sungSet := make(map[int64]bool, len(sung))
			for _, id := range sung {
				sungSet[id] = true
			}
			songs, err = exploreSongs(ctx, db, memberID, scoredIDs(ids[:min(len(ids), 500)]), sungSet)
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", songs)
	}
}

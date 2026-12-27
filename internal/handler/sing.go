package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// singWindow is the one place the "sung today" window is defined (SQL interval).
const singWindow = `interval '6 hours'`

// sungToday returns song ids with a live SING action in the window, most recent first, distinct.
func sungToday(ctx context.Context, db *sql.DB, memberID int64) ([]int64, error) {
	rows, err := db.QueryContext(ctx, `select song_info_id from member_action
		where member_id = $1 and action_type = 'SING' and deleted_at is null and created_at > now() - `+singWindow+`
		group by song_info_id order by max(created_at) desc`, memberID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func SingSong(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		songID, err := strconv.ParseInt(c.Param("songId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid songId", nil)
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
		// shortcut: not-exists + insert is not atomic, so a simultaneous double tap can write 2 rows; the app guards in-flight taps, upgrade to an advisory lock if it shows up.
		_, err = db.ExecContext(c.Request.Context(), `insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score)
			select m.member_id, m.gender, m.birthyear, $2, 'SING', 3 from member m where m.member_id = $1
			and not exists (select 1 from member_action a where a.member_id = $1 and a.song_info_id = $2
				and a.action_type = 'SING' and a.deleted_at is null and a.created_at > now() - `+singWindow+`)`, c.GetInt64("memberId"), songID)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songId": songID, "isSungToday": true})
	}
}

func UnsingSong(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		songID, err := strconv.ParseInt(c.Param("songId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid songId", nil)
			return
		}
		_, err = db.ExecContext(c.Request.Context(), `update member_action set deleted_at = now()
			where member_id = $1 and song_info_id = $2 and action_type = 'SING' and deleted_at is null and created_at > now() - `+singWindow,
			c.GetInt64("memberId"), songID)
		if err == nil { // 이때 코노 지도에 띄운 것도 내린다
			_, err = db.ExecContext(c.Request.Context(), `delete from kono_song where member_id = $1 and song_info_id = $2 and created_at > now() - `+singWindow,
				c.GetInt64("memberId"), songID)
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songId": songID, "isSungToday": false})
	}
}

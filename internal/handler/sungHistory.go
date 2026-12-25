package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

const (
	sungListMax = 500 // shortcut: 최근 500개만 준다. 이만큼 적는 회원이 생기면 이어 받기를 넣는다
	sungAddMax  = 50
	myKeyMax    = 6
)

// SungSong is one SING record. SungOn is the Korean day it belongs to; a day ends at 6 a.m., like a kono room.
type SungSong struct {
	ExploreSong
	SungID int64  `json:"sungId"`
	SungOn string `json:"sungOn"`
	MyKey  *int   `json:"myKey"` // 0 = 원키, null = 안 적음
}

// myKey returns the key the member saved for the song, nil when there is none.
func myKey(ctx context.Context, db *sql.DB, memberID, songID int64) (*int, error) {
	var key *int
	err := db.QueryRowContext(ctx, `select song_key from member_song_key where member_id = $1 and song_info_id = $2`, memberID, songID).Scan(&key)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return key, err
}

func sungSongs(ctx context.Context, db *sql.DB, memberID int64) ([]SungSong, error) {
	rows, err := db.QueryContext(ctx, `select a.member_action_id, a.song_info_id,
			to_char(a.created_at at time zone 'Asia/Seoul' - interval '6 hours', 'YYYY-MM-DD'), k.song_key,
			a.created_at > now() - `+singWindow+`
		from member_action a
		left join member_song_key k on k.member_id = a.member_id and k.song_info_id = a.song_info_id
		where a.member_id = $1 and a.action_type = 'SING' and a.deleted_at is null
		order by a.created_at desc, a.member_action_id desc limit $2`, memberID, sungListMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sung := []SungSong{}
	ids, today := []int64{}, map[int64]bool{}
	for rows.Next() {
		var s SungSong
		var songID int64
		var now bool
		if err := rows.Scan(&s.SungID, &songID, &s.SungOn, &s.MyKey, &now); err != nil {
			return nil, err
		}
		sung, ids = append(sung, s), append(ids, songID)
		today[songID] = today[songID] || now
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	songs, err := exploreSongs(ctx, db, memberID, scoredIDs(ids), today)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]ExploreSong, len(songs))
	for _, s := range songs {
		byID[s.SongInfoId] = s
	}
	out := make([]SungSong, 0, len(sung))
	for i, s := range sung {
		if song, ok := byID[ids[i]]; ok {
			s.ExploreSong = song
			out = append(out, s)
		}
	}
	return out, nil
}

// ListSung godoc
// @Summary      부른 노래 기록
// @Description  내가 불렀다고 적은 기록을 최근 순으로 최대 500개 반환합니다. 하루는 한국 시각 새벽 6시에 바뀝니다.
// @Tags         Songs
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=[]SungSong} "성공"
// @Router       /v1/songs/sung [get]
// @Security BearerAuth
func ListSung(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID, ok := sungMember(c)
		if !ok {
			return
		}
		songs, err := sungSongs(c.Request.Context(), db, memberID)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", songs)
	}
}

func sungMember(c *gin.Context) (int64, bool) {
	memberID := c.GetInt64("memberId")
	if memberID <= 0 {
		pkg.BaseResponse(c, http.StatusUnauthorized, "unauthorized", nil)
	}
	return memberID, memberID > 0
}

type addSungRequest struct {
	SongIDs []int64 `json:"songIds"`
}

// AddSung godoc
// @Summary      부른 곡 한 번에 적기
// @Description  1~50곡을 불렀다고 적습니다. 6시간 안에 이미 적은 곡과 없는 곡은 건너뛰고, 새로 적은 수를 added로 줍니다.
// @Tags         Songs
// @Accept       json
// @Produce      json
// @Param        songIds body addSungRequest true "songIds"
// @Router       /v1/songs/sung [post]
// @Security BearerAuth
func AddSung(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID, ok := sungMember(c)
		if !ok {
			return
		}
		var req addSungRequest
		if err := c.ShouldBindJSON(&req); err != nil || len(req.SongIDs) == 0 || len(req.SongIDs) > sungAddMax {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - songIds must have 1 to 50 songs", nil)
			return
		}
		res, err := db.ExecContext(c.Request.Context(), `insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score)
			select m.member_id, m.gender, m.birthyear, s.song_info_id, 'SING', 3
			from member m join song_info s on s.song_info_id = any($2) and s.deleted_at is null
			where m.member_id = $1 and not exists (select 1 from member_action a where a.member_id = $1 and a.song_info_id = s.song_info_id
				and a.action_type = 'SING' and a.deleted_at is null and a.created_at > now() - `+singWindow+`)`, memberID, req.SongIDs)
		if err != nil {
			keepListFail(c, err)
			return
		}
		added, err := res.RowsAffected()
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"added": added})
	}
}

// DeleteSung godoc
// @Summary      부른 노래 기록 지우기
// @Description  내 기록 하나를 지웁니다. 언제 적은 것이든 지울 수 있고, 없어도 200입니다.
// @Tags         Songs
// @Produce      json
// @Param        sungId path int true "sungId"
// @Router       /v1/songs/sung/{sungId} [delete]
// @Security BearerAuth
func DeleteSung(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID, ok := sungMember(c)
		if !ok {
			return
		}
		sungID, err := strconv.ParseInt(c.Param("sungId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid sungId", nil)
			return
		}
		if _, err := db.ExecContext(c.Request.Context(), `update member_action set deleted_at = now()
			where member_action_id = $1 and member_id = $2 and action_type = 'SING' and deleted_at is null`, sungID, memberID); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

type myKeyRequest struct {
	Key *int `json:"key"`
}

// PutMyKey godoc
// @Summary      내 키 적기
// @Description  곡마다 내 키를 -6~6으로 적습니다. 0은 원키, null은 지우기입니다. 나만 봅니다.
// @Tags         Songs
// @Accept       json
// @Produce      json
// @Param        songId path int true "songId"
// @Param        key body myKeyRequest true "key"
// @Router       /v1/songs/{songId}/my-key [put]
// @Security BearerAuth
func PutMyKey(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID, songID, ok := unknownParams(c)
		if !ok {
			return
		}
		var req myKeyRequest
		if err := c.ShouldBindJSON(&req); err != nil || (req.Key != nil && (*req.Key < -myKeyMax || *req.Key > myKeyMax)) {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - key must be -6 to 6 or null", nil)
			return
		}
		ctx := c.Request.Context()
		if req.Key == nil {
			if _, err := db.ExecContext(ctx, `delete from member_song_key where member_id = $1 and song_info_id = $2`, memberID, songID); err != nil {
				keepListFail(c, err)
				return
			}
		} else {
			res, err := db.ExecContext(ctx, `insert into member_song_key (member_id, song_info_id, song_key)
				select $1, song_info_id, $3 from song_info where song_info_id = $2 and deleted_at is null
				on conflict (member_id, song_info_id) do update set song_key = excluded.song_key, updated_at = now()`, memberID, songID, *req.Key)
			if err != nil {
				keepListFail(c, err)
				return
			}
			if n, _ := res.RowsAffected(); n == 0 {
				pkg.BaseResponse(c, http.StatusNotFound, "error - no song", nil)
				return
			}
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songId": songID, "myKey": req.Key})
	}
}

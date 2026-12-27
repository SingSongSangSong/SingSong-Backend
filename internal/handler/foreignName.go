package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"net/http"

	"github.com/gin-gonic/gin"
)

const foreignNamesMax = 100

type foreignNamesRequest struct {
	SongIDs []int64 `json:"songIds"`
}

// ForeignName is what a visitor who cannot read Hangul sees next to the song. Empty means we do not know it.
// ArtistEn is also empty for an artist without Hangul: あいみょん stays あいみょん, and only a search reads singer (Aimyon).
type ForeignName struct {
	SongID    int64  `json:"songId"`
	NameEn    string `json:"nameEn"`
	NameRoman string `json:"nameRoman"`
	ArtistEn  string `json:"artistEn"`
	singer    string
}

// SongForeignNames godoc
// @Summary      곡의 영어 제목과 발음
// @Description  1~100곡의 공식 영어 제목, 로마자 발음, 가수의 영어 이름을 줍니다. 모르는 칸은 빈 글자이고, 이름이 하나도 없는 곡은 빠집니다.
// @Tags         Songs
// @Accept       json
// @Produce      json
// @Param        songIds body foreignNamesRequest true "songIds"
// @Success      200 {object} pkg.BaseResponseStruct{data=[]ForeignName} "성공"
// @Router       /v1/songs/names [post]
// @Security BearerAuth
func SongForeignNames(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req foreignNamesRequest
		if err := c.ShouldBindJSON(&req); err != nil || len(req.SongIDs) == 0 || len(req.SongIDs) > foreignNamesMax {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - songIds must have 1 to 100 songs", nil)
			return
		}
		found, err := foreignNames(c.Request.Context(), db, req.SongIDs)
		if err != nil {
			keepListFail(c, err)
			return
		}
		names := []ForeignName{}
		for _, n := range found {
			names = append(names, n)
		}
		pkg.BaseResponse(c, http.StatusOK, "success", names)
	}
}

func foreignNames(ctx context.Context, db *sql.DB, ids []int64) (map[int64]ForeignName, error) {
	rows, err := db.QueryContext(ctx, `select f.song_info_id, f.name_en, f.name_roman, case when s.artist_name ~ '[가-힣]' then f.artist_en else '' end, f.artist_en
		from song_foreign_name f join song_info s using (song_info_id) where f.song_info_id = any($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[int64]ForeignName{}
	for rows.Next() {
		var n ForeignName
		if err := rows.Scan(&n.SongID, &n.NameEn, &n.NameRoman, &n.ArtistEn, &n.singer); err != nil {
			return nil, err
		}
		names[n.SongID] = n
	}
	return names, rows.Err()
}

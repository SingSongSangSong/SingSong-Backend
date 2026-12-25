package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"net/http"

	"github.com/gin-gonic/gin"
)

const foreignNamesMax = 100

type foreignNamesRequest struct {
	SongIDs []int64 `json:"songIds"`
}

// ForeignName is what a visitor who cannot read Hangul sees next to the song. Empty means we do not know it.
type ForeignName struct {
	SongID    int64  `json:"songId"`
	NameEn    string `json:"nameEn"`
	NameRoman string `json:"nameRoman"`
	ArtistEn  string `json:"artistEn"`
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
		rows, err := db.QueryContext(c.Request.Context(), `select song_info_id, name_en, name_roman, artist_en
			from song_foreign_name where song_info_id = any($1)`, req.SongIDs)
		if err != nil {
			keepListFail(c, err)
			return
		}
		defer rows.Close()
		names := []ForeignName{}
		for rows.Next() {
			var n ForeignName
			if err := rows.Scan(&n.SongID, &n.NameEn, &n.NameRoman, &n.ArtistEn); err != nil {
				keepListFail(c, err)
				return
			}
			names = append(names, n)
		}
		if err := rows.Err(); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", names)
	}
}

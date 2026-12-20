package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"net/http"

	"github.com/gin-gonic/gin"
)

const pickLimit = 100

// Fixed SQL fragments chosen by key; user input never reaches the query text.
var pickGenres = map[string]string{
	"all":    "true",
	"ballad": "genre like '%발라드%'",
	"dance":  "genre like '%댄스%'",
	"hiphop": "genre like '%랩/힙합%'",
	"rnb":    "genre like '%R&B%'",
	"rock":   "(genre like '%록/메탈%' or genre like '%인디%')",
	"trot":   "genre like '%트로트%'",
	"pop":    "(genre like '%POP%' and genre not like '%J-POP%')",
	"jpop":   "genre like '%J-POP%'",
	"duet":   "duet",
	"high":   "high",
}

var pickGenders = map[string]string{
	"any":    "true",
	"male":   "artist_gender = '남성'",
	"female": "artist_gender = '여성'",
}

type PickSong struct {
	Rank       int    `json:"rank"`
	SongID     int64  `json:"songId"`
	SongName   string `json:"songName"`
	SingerName string `json:"singerName"`
	SongNumber int    `json:"songNumber"`
	Album      string `json:"album"`
}

// Pick godoc
// @Summary      노래 뽑기 후보
// @Description  장르·가수 성별에 맞는 곡 중 멜론 좋아요 1만 이상 곡을 무작위로 최대 100곡 반환하고, 모자라면 인기 순으로 채웁니다(앱이 이 중 하나를 무작위로 뽑습니다). 회원이 몰라요로 표시한 곡은 빼고 순위를 다시 매깁니다. 0곡이면 빈 배열입니다.
// @Tags         Songs
// @Produce      json
// @Param        genre  query string true "all, ballad, dance, hiphop, rnb, rock, trot, pop, jpop, duet, high"
// @Param        gender query string true "male, female, any"
// @Success      200 {object} pkg.BaseResponseStruct{data=[]PickSong} "성공"
// @Router       /v1/pick [get]
// @Security BearerAuth
func Pick(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		genre, okG := pickGenres[c.Query("genre")]
		gender, okS := pickGenders[c.Query("gender")]
		if !okG || !okS {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid genre or gender", nil)
			return
		}
		ctx := c.Request.Context()
		unknown, err := unknownSongIDs(ctx, db, c.GetInt64("memberId"))
		if err != nil {
			keepListFail(c, err)
			return
		}
		rows, err := db.QueryContext(ctx, `select song_info_id, song_name, artist_name, song_number, coalesce(album, '')
			from song_info
			where deleted_at is null and song_number is not null and not coalesce(is_mr, false) and not coalesce(is_live, false)
			and `+genre+` and `+gender+`
			order by `+airec.KnownFirst+`, coalesce(tj_score, 0) + popularity desc, coalesce(melon_likes, 0) desc, song_info_id
			limit $1`, pickLimit+len(unknown))
		if err != nil {
			keepListFail(c, err)
			return
		}
		defer rows.Close()
		skip := make(map[int64]bool, len(unknown))
		for _, id := range unknown {
			skip[id] = true
		}
		songs := []PickSong{}
		for rows.Next() && len(songs) < pickLimit {
			var s PickSong
			if err := rows.Scan(&s.SongID, &s.SongName, &s.SingerName, &s.SongNumber, &s.Album); err != nil {
				keepListFail(c, err)
				return
			}
			if skip[s.SongID] {
				continue
			}
			s.Rank = len(songs) + 1
			songs = append(songs, s)
		}
		if err := rows.Err(); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", songs)
	}
}

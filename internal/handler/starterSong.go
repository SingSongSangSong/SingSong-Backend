package handler

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"

	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
)

var starterKinds = []string{"kpop", "jpop", "cpop", "pop"}

// StarterSong is a song a visitor probably knows already, picked by hand.
type StarterSong struct {
	V2ChartSong
	Kind string `json:"kind"`
}

// StarterSongs godoc
// @Summary      종류별 대표곡
// @Description  고른 종류의 대표곡을 종류마다 번갈아 줍니다. 아직 고른 곡이 없으면 빈 목록입니다.
// @Tags         Songs
// @Accept       json
// @Produce      json
// @Param        kinds query string true "쉼표로 나눈 종류. kpop, jpop, cpop, pop"
// @Success      200 {object} pkg.BaseResponseStruct{data=[]StarterSong} "성공"
// @Router       /v1/songs/starter [get]
// @Security BearerAuth
func StarterSongs(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		kinds := []string{}
		for _, kind := range strings.Split(c.Query("kinds"), ",") {
			if !slices.Contains(starterKinds, kind) {
				pkg.BaseResponse(c, http.StatusBadRequest, "error - kinds must be kpop, jpop, cpop or pop", nil)
				return
			}
			if !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
		}
		songs, err := starterSongs(c.Request.Context(), db, kinds)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", songs)
	}
}

func starterSongs(ctx context.Context, db *sql.DB, kinds []string) ([]StarterSong, error) {
	byKind, err := starterIDs(ctx, db)
	if err != nil {
		return nil, err
	}
	ids, kindOf := []int64{}, map[int64]string{}
	for i, more := 0, true; more; i++ {
		more = false
		for _, kind := range kinds {
			if i < len(byKind[kind]) {
				ids, more = append(ids, byKind[kind][i]), true
				kindOf[byKind[kind][i]] = kind
			}
		}
	}
	found, err := models.SongInfos(
		qm.Where("song_info_id = any(?)", ids),
		qm.OrderBy("array_position(?::bigint[], song_info_id)", ids),
	).All(ctx, db)
	if err != nil {
		return nil, err
	}
	songs := []StarterSong{}
	for i, s := range found {
		songs = append(songs, StarterSong{Kind: kindOf[s.SongInfoID], V2ChartSong: V2ChartSong{
			Ranking:           i + 1,
			SongInfoId:        int(s.SongInfoID),
			ArtistName:        s.ArtistName,
			SongName:          s.SongName,
			SongNumber:        s.SongNumber,
			Album:             s.Album.String,
			MelonLink:         CreateMelonLinkByMelonSongId(s.MelonSongID),
			LyricsYoutubeLink: s.LyricsVideoLink.String,
			TJYoutubeLink:     s.TJYoutubeLink.String,
			LyricsVideoID:     ExtractVideoID(s.LyricsVideoLink.String),
			TJVideoID:         TJVideoID(s.TJYoutubeLink.String),
		}})
	}
	return songs, nil
}

// starterIDs returns the songs that can be shown, in the picked order. A kind without songs has no key.
func starterIDs(ctx context.Context, db *sql.DB) (map[string][]int64, error) {
	rows, err := db.QueryContext(ctx, `select w.kind, w.song_info_id from starter_song w join song_info s using (song_info_id)
		where s.deleted_at is null and not coalesce(s.is_mr, false) and not coalesce(s.is_live, false) order by w.kind, w.position`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]int64{}
	for rows.Next() {
		var kind string
		var id int64
		if err := rows.Scan(&kind, &id); err != nil {
			return nil, err
		}
		out[kind] = append(out[kind], id)
	}
	return out, rows.Err()
}

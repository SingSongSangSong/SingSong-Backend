package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	similarSeedMax = 3
	similarSize    = 20
)

// mainArtist: "빅뱅(Feat.지은)" and "빅뱅" are the same singer.
func mainArtist(name string) string {
	if i := strings.IndexAny(name, "(,"); i > 0 {
		name = name[:i]
	}
	return strings.ToLower(strings.TrimSpace(name))
}

// similarSongIDs takes turns between the seeds' nearest songs, so songs of different genres do not average into one.
func similarSongIDs(ctx context.Context, db *sql.DB, deps airec.Deps, seeds, skip []int64, otherArtists bool) ([]int64, error) {
	lists := make([][]int64, len(seeds))
	all := slices.Clone(seeds)
	for i, id := range seeds {
		ids, err := airec.SimilarToSong(ctx, deps, id)
		if err != nil {
			return nil, err
		}
		lists[i] = ids
		all = append(all, ids...)
	}
	type song struct{ key, artist string }
	songs := map[int64]song{}
	rows, err := db.QueryContext(ctx, `select song_info_id, song_name, artist_name from song_info where song_info_id = any($1) and deleted_at is null`, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var title, artist string
		if err := rows.Scan(&id, &title, &artist); err != nil {
			return nil, err
		}
		songs[id] = song{airec.DedupeKey(title, artist), mainArtist(artist)}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	seen, artists := map[string]bool{}, map[string]bool{}
	for _, id := range seeds {
		seen[songs[id].key] = true
		artists[songs[id].artist] = true
	}
	out := []int64{}
	for left := true; left; {
		left = false
		for i := range lists {
			for len(lists[i]) > 0 && len(out) < similarSize {
				id := lists[i][0]
				lists[i] = lists[i][1:]
				s, ok := songs[id]
				if !ok || seen[s.key] || slices.Contains(skip, id) || otherArtists && artists[s.artist] {
					continue
				}
				seen[s.key] = true
				out = append(out, id)
				left = true
				break
			}
		}
	}
	return out, nil
}

// SimilarSongs godoc
// @Summary      고른 노래와 비슷한 노래
// @Description  1~3곡을 고르면 비슷한 곡을 최대 20곡 반환합니다. AI 한도를 쓰지 않습니다.
// @Tags         Recommendation
// @Produce      json
// @Param        songIds       query string true  "쉼표로 나눈 곡 번호 1~3개"
// @Param        otherArtists  query bool   false "true면 고른 곡의 가수를 뺀다"
// @Router       /v1/recommend/similar [get]
// @Security BearerAuth
func SimilarSongs(db *sql.DB, deps airec.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		parts := strings.Split(c.Query("songIds"), ",")
		seeds := []int64{}
		for _, p := range parts {
			id, err := strconv.ParseInt(p, 10, 64)
			if err != nil || len(parts) > similarSeedMax {
				pkg.BaseResponse(c, http.StatusBadRequest, "error - songIds must be 1 to 3 song ids", nil)
				return
			}
			seeds = append(seeds, id)
		}
		ctx, memberID := c.Request.Context(), c.GetInt64("memberId")
		songs, err := func() ([]ExploreSong, error) {
			unknown, err := unknownSongIDs(ctx, db, memberID)
			if err != nil {
				return nil, err
			}
			sungIDs, err := sungToday(ctx, db, memberID)
			if err != nil {
				return nil, err
			}
			sung := make(map[int64]bool, len(sungIDs))
			for _, id := range sungIDs {
				sung[id] = true
			}
			ids, err := similarSongIDs(ctx, db, deps, seeds, unknown, c.Query("otherArtists") == "true")
			if err != nil {
				return nil, err
			}
			return exploreSongs(ctx, db, memberID, scoredIDs(ids), sung)
		}()
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songs": songs})
	}
}

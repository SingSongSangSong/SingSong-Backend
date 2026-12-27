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
	Recent     []AiSongResponse `json:"recent"` // 최근 본 곡, 최대 3개. songs와 겹칠 수 있다(취향 태그가 있을 때)
	Songs      []AiSongResponse `json:"songs"`
	NeedsTaste bool             `json:"needsTaste"`
	Basis      string           `json:"basis"` // 앱이 그대로 보여 주는 기준 줄, 예 "발라드·이별 · 남자 노래 · 보관한 곡 포함"
}

// singNowBasis names what the list was built from (lead), the sing gender filter, and whether the app mixes in keeps.
func singNowBasis(ctx context.Context, db *sql.DB, memberId int64, lead []string, pref airec.Pref, tokenGender string) (string, error) {
	parts := slices.Clone(lead)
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

const recentReason = "최근 본 곡"

// recentSongs returns the 3 songs the member opened last, latest first, without deleted and "몰라요" songs.
func recentSongs(ctx context.Context, db *sql.DB, memberID int64, unknown []int64) ([]airec.Scored, error) {
	rows, err := db.QueryContext(ctx, `select s.song_info_id, s.song_name, s.artist_name
		from member_action a join song_info s using (song_info_id)
		where a.member_id = $1 and a.action_type = 'CLICK' and a.deleted_at is null and s.deleted_at is null
			and s.song_info_id <> all($2)
		group by s.song_info_id order by max(a.member_action_id) desc limit 3`, memberID, unknown)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []airec.Scored
	for rows.Next() {
		s := airec.Scored{Reasons: []string{recentReason}}
		if err := rows.Scan(&s.SongInfoID, &s.Title, &s.Artist); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// takeTurns deals up to 20 songs out of both lists one by one. The same song under another number counts once,
// and a song already shown never comes back.
func takeTurns(a, b, shown []airec.Scored) []airec.Scored {
	var out []airec.Scored
	seen := map[string]bool{}
	for _, s := range shown {
		seen[airec.DedupeKey(s.Title, s.Artist)] = true
	}
	lists := [][]airec.Scored{a, b}
	for len(lists[0])+len(lists[1]) > 0 && len(out) < 20 {
		for i := range lists {
			for len(lists[i]) > 0 && len(out) < 20 {
				s := lists[i][0]
				lists[i] = lists[i][1:]
				if k := airec.DedupeKey(s.Title, s.Artist); !seen[k] {
					seen[k] = true
					out = append(out, s)
					break
				}
			}
		}
	}
	return out
}

// SingNow godoc
// @Summary      지금 부르기 좋은 노래
// @Description  recent는 최근 본 곡(최대 3개)입니다. songs는 저장된 취향 태그(최대 3개)로 고른 최대 20곡이고, 태그가 없으면 최근 본 곡과 비슷한 노래와 마지막으로 연 장르의 노래입니다. 셋 다 없거나 비회원이면 needsTaste가 true입니다.
// @Tags         Recommendation
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=SingNowResponse} "성공"
// @Router       /v1/recommend/sing-now [get]
// @Security BearerAuth
func SingNow(db *sql.DB, deps airec.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		fail := func(err error) {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
		}
		id, _ := c.Get("memberId")
		memberId, _ := id.(int64)
		if memberId <= 0 {
			pkg.BaseResponse(c, http.StatusOK, "success", SingNowResponse{Recent: []AiSongResponse{}, Songs: []AiSongResponse{}, NeedsTaste: true})
			return
		}
		pref, _, err := airec.LoadPref(ctx, db, memberId)
		if err != nil {
			fail(err)
			return
		}
		unknown, err := unknownSongIDs(ctx, db, memberId)
		if err != nil {
			fail(err)
			return
		}
		viewed, err := recentSongs(ctx, db, memberId, unknown)
		if err != nil {
			fail(err)
			return
		}

		g, _ := c.Get("gender")
		gs, _ := g.(string)
		b, _ := c.Get("birthYear")
		bs, _ := b.(string)
		year, _ := strconv.Atoi(bs) // 0 = unknown
		u := airec.User{MemberID: memberId, Gender: gs, BirthYear: year}
		d := deps
		d.Rand = rand.New(rand.NewSource(time.Now().UnixNano())) // *rand.Rand is not goroutine-safe

		var ranked []airec.Scored
		var lead []string // what the list was built from, for the basis line
		if len(pref.Tags) > 0 {
			res, err := airec.RecommendTags(ctx, d, u, pref.Tags)
			if err != nil {
				fail(err)
				return
			}
			ranked = res.Songs
			labels := make([]string, len(pref.Tags))
			for i, t := range pref.Tags {
				labels[i] = airec.TagLabel[t]
			}
			lead = []string{strings.Join(labels, "·")}
		} else {
			// no taste picked: go on from the songs and the genre of last time
			var similar, tagged []airec.Scored
			if len(viewed) > 0 {
				seeds := make([]int64, len(viewed))
				for i, s := range viewed {
					seeds[i] = s.SongInfoID
				}
				if similar, err = airec.SimilarToSet(ctx, d, u, seeds, unknown, 20); err != nil {
					fail(err)
					return
				}
				lead = append(lead, airec.SeedReason(viewed[0].Title))
			}
			if tag := lastTag(ctx, deps.RDB, memberId); tag != "" {
				res, err := airec.RecommendTags(ctx, d, u, []string{tag})
				if err != nil {
					fail(err)
					return
				}
				if tagged = res.Songs; len(tagged) > 0 {
					lead = append(lead, airec.TagLabel[tag])
				}
			}
			ranked = takeTurns(similar, tagged, viewed)
		}
		// RecommendTags returns a fixed 20, so a "몰라요" song can leave the list one short
		ranked = slices.DeleteFunc(ranked, func(s airec.Scored) bool { return slices.Contains(unknown, s.SongInfoID) })
		songs, err := fillAiSongs(ctx, db, memberId, ranked)
		if err != nil {
			fail(err)
			return
		}
		recent, err := fillAiSongs(ctx, db, memberId, viewed)
		if err != nil {
			fail(err)
			return
		}
		if len(pref.Tags) == 0 && len(songs) == 0 {
			pkg.BaseResponse(c, http.StatusOK, "success", SingNowResponse{Recent: recent, Songs: songs, NeedsTaste: true})
			return
		}
		basis, err := singNowBasis(ctx, db, memberId, lead, pref, gs)
		if err != nil {
			fail(err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", SingNowResponse{Recent: recent, Songs: songs, Basis: basis})
	}
}

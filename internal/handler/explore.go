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
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type ExploreSong struct {
	AiSongResponse
	IsSungToday bool `json:"isSungToday"`
}

type exploreKeepRow struct {
	KeepListID int64         `json:"keepListId"`
	Name       string        `json:"name"`
	Songs      []ExploreSong `json:"songs"`
}

type exploreResponse struct {
	SungToday []ExploreSong    `json:"sungToday"`
	SeedKind  string           `json:"seedKind"`
	Next      []ExploreSong    `json:"next"`
	KeepLists []exploreKeepRow `json:"keepLists"`
}

func exploreSongs(ctx context.Context, db *sql.DB, memberID int64, ranked []airec.Scored, sung map[int64]bool) ([]ExploreSong, error) {
	filled, err := fillAiSongs(ctx, db, memberID, ranked)
	if err != nil {
		return nil, err
	}
	out := make([]ExploreSong, len(filled))
	for i, s := range filled {
		out[i] = ExploreSong{AiSongResponse: s, IsSungToday: sung[s.SongInfoId]}
	}
	return out, nil
}

// exploreUser reads the caller from the gin context, like SingNow.
func exploreUser(c *gin.Context, deps airec.Deps) (airec.Deps, airec.User) {
	gs, _ := c.Get("gender")
	g, _ := gs.(string)
	bs, _ := c.Get("birthYear")
	b, _ := bs.(string)
	year, _ := strconv.Atoi(b) // 0 = unknown
	d := deps
	d.Rand = rand.New(rand.NewSource(time.Now().UnixNano())) // *rand.Rand is not goroutine-safe: one per goroutine
	return d, airec.User{MemberID: c.GetInt64("memberId"), Gender: g, BirthYear: year}
}

func idQuery(ctx context.Context, db *sql.DB, q string, args ...any) ([]int64, error) {
	rows, err := db.QueryContext(ctx, q, args...)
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

// keepListSongIDs returns the live songs of a keep list, most recently added first.
func keepListSongIDs(ctx context.Context, db *sql.DB, keepListID int64) ([]int64, error) {
	return idQuery(ctx, db, `select song_info_id from keep_song where keep_list_id = $1 and deleted_at is null order by keep_song_id desc`, keepListID)
}

// keepListRecommend recommends songs like the list's 50 most recent ones, excluding the whole list and today's songs.
func keepListRecommend(ctx context.Context, db *sql.DB, deps airec.Deps, u airec.User, keepListID int64, sungIDs, unknown []int64, sung map[int64]bool, n int) ([]ExploreSong, error) {
	ids, err := keepListSongIDs(ctx, db, keepListID)
	if err != nil {
		return nil, err
	}
	seeds := ids[:min(len(ids), 50)]
	ranked, err := airec.SimilarToSet(ctx, deps, u, seeds, slices.Concat(ids, sungIDs, unknown), n)
	if err != nil {
		return nil, err
	}
	return exploreSongs(ctx, db, u.MemberID, ranked, sung)
}

func exploreNext(ctx context.Context, db *sql.DB, deps airec.Deps, u airec.User, sungIDs, unknown []int64, sung map[int64]bool) (kind string, songs []ExploreSong, err error) {
	var ranked []airec.Scored
	skip := slices.Concat(sungIDs, unknown) // sung today + "몰라요" songs never come back
	if len(sungIDs) > 0 {
		kind = "sung"
		ranked, err = airec.SimilarToSet(ctx, deps, u, sungIDs, skip, 20)
	} else if recent, rerr := idQuery(ctx, db, `select song_info_id from member_action
		where member_id = $1 and action_type in ('CLICK','KEEP') and deleted_at is null
		group by song_info_id order by max(created_at) desc limit 10`, u.MemberID); rerr != nil {
		err = rerr
	} else if len(recent) > 0 {
		kind = "recent"
		ranked, err = airec.SimilarToSet(ctx, deps, u, recent, skip, 20)
	} else if pref, ok, perr := airec.LoadPref(ctx, db, u.MemberID); perr != nil {
		err = perr
	} else if ok && len(pref.Tags) > 0 {
		kind = "taste"
		var res airec.Result
		if res, err = airec.RecommendTags(ctx, deps, u, pref.Tags); err == nil {
			for _, s := range res.Songs {
				if !sung[s.SongInfoID] && !slices.Contains(unknown, s.SongInfoID) { // RecommendTags returns a fixed 20: filtering can leave it short
					ranked = append(ranked, s)
				}
			}
			if len(ranked) == 0 { // tags matched nothing: next must never be empty
				ranked, err = airec.SimilarToSet(ctx, deps, u, nil, skip, 20)
			}
		}
	} else {
		kind = "popular"
		ranked, err = airec.SimilarToSet(ctx, deps, u, nil, skip, 20)
	}
	if err != nil {
		return "", nil, err
	}
	songs, err = exploreSongs(ctx, db, u.MemberID, ranked, sung)
	return kind, songs, err
}

// Explore godoc
// @Summary      탐색
// @Description  오늘 부른 곡, 씨앗 기반 추천(next), 보관함별 추천 줄을 반환합니다.
// @Tags         Recommendation
// @Produce      json
// @Router       /v1/explore [get]
// @Security BearerAuth
func Explore(db *sql.DB, deps airec.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		fail := func(err error) {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
		}
		ctx := c.Request.Context()
		memberID := c.GetInt64("memberId")
		sungIDs, err := sungToday(ctx, db, memberID)
		if err != nil {
			fail(err)
			return
		}
		sung := make(map[int64]bool, len(sungIDs))
		for _, id := range sungIDs {
			sung[id] = true
		}
		unknown, err := unknownSongIDs(ctx, db, memberID)
		if err != nil {
			fail(err)
			return
		}
		sungSongs, err := exploreSongs(ctx, db, memberID, scoredIDs(sungIDs), sung)
		if err != nil {
			fail(err)
			return
		}
		type listRow struct {
			id   int64
			name string
		}
		var lists []listRow
		rows, err := db.QueryContext(ctx, `select kl.keep_list_id, kl.keep_name from keep_list kl
			where kl.member_id = $1 and kl.deleted_at is null
			and (select count(*) from keep_song where keep_list_id = kl.keep_list_id and deleted_at is null) >= 3
			order by kl.keep_list_id limit 5`, memberID)
		if err != nil {
			fail(err)
			return
		}
		for rows.Next() {
			var l listRow
			if err := rows.Scan(&l.id, &l.name); err != nil {
				rows.Close()
				fail(err)
				return
			}
			lists = append(lists, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			fail(err)
			return
		}

		var wg sync.WaitGroup
		var kind string
		var next []ExploreSong
		var nextErr error
		listSongs := make([][]ExploreSong, len(lists))
		listErrs := make([]error, len(lists))
		wg.Add(1 + len(lists))
		go func() {
			defer wg.Done()
			d, u := exploreUser(c, deps)
			kind, next, nextErr = exploreNext(ctx, db, d, u, sungIDs, unknown, sung)
		}()
		for i, l := range lists {
			go func() {
				defer wg.Done()
				d, u := exploreUser(c, deps)
				listSongs[i], listErrs[i] = keepListRecommend(ctx, db, d, u, l.id, sungIDs, unknown, sung, 10)
			}()
		}
		wg.Wait()
		if nextErr != nil {
			fail(nextErr)
			return
		}
		resp := exploreResponse{SungToday: sungSongs, SeedKind: kind, Next: next, KeepLists: []exploreKeepRow{}}
		for i, l := range lists {
			if listErrs[i] != nil { // one secondary row must not fail the page: report it, drop the row
				pkg.SendToSentryWithStack(c, listErrs[i])
				continue
			}
			if len(listSongs[i]) > 0 {
				resp.KeepLists = append(resp.KeepLists, exploreKeepRow{KeepListID: l.id, Name: l.name, Songs: listSongs[i]})
			}
		}
		pkg.BaseResponse(c, http.StatusOK, "success", resp)
	}
}

func scoredIDs(ids []int64) []airec.Scored {
	out := make([]airec.Scored, len(ids))
	for i, id := range ids {
		out[i].SongInfoID = id
	}
	return out
}

// KeepListRecommend godoc
// @Summary      보관함 추천
// @Description  보관함 곡과 비슷한 곡을 최대 20곡 반환합니다.
// @Tags         Recommendation
// @Produce      json
// @Router       /v1/keep-lists/{keepListId}/recommend [get]
// @Security BearerAuth
func KeepListRecommend(db *sql.DB, deps airec.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, _, ok := ownedKeepListParam(c, db)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		sungIDs, err := sungToday(ctx, db, c.GetInt64("memberId"))
		var unknown []int64
		if err == nil {
			unknown, err = unknownSongIDs(ctx, db, c.GetInt64("memberId"))
		}
		var songs []ExploreSong
		if err == nil {
			sung := make(map[int64]bool, len(sungIDs))
			for _, s := range sungIDs {
				sung[s] = true
			}
			d, u := exploreUser(c, deps)
			songs, err = keepListRecommend(ctx, db, d, u, id, sungIDs, unknown, sung, 20)
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songs": songs})
	}
}

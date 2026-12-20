package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/game"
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

type exploreSungRow struct {
	SongID int64         `json:"songId"`
	Songs  []ExploreSong `json:"songs"`
}

type exploreResponse struct {
	SungToday   []ExploreSong    `json:"sungToday"`
	SeedKind    string           `json:"seedKind"`
	Next        []ExploreSong    `json:"next"`
	SungSimilar []exploreSungRow `json:"sungSimilar"`
	KeepLists   []exploreKeepRow `json:"keepLists"`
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
		// one row per song sung today (most recent first): the averaged "next" drifts to the densest genre (ballads)
		sungSeeds := sungIDs[:min(len(sungIDs), sungRowLimit)]
		sungRows := make([][]ExploreSong, len(sungSeeds))
		sungErrs := make([]error, len(sungSeeds))
		wg.Add(1 + len(lists) + len(sungSeeds))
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
		sungKeys := make(map[string]bool, len(sungSongs)) // other numbers of a sung song: SimilarToSet only dedupes its own seed
		for _, s := range sungSongs {
			sungKeys[airec.DedupeKey(s.SongName, s.SingerName)] = true
		}
		for i, id := range sungSeeds {
			go func() {
				defer wg.Done()
				d, u := exploreUser(c, deps)
				var ranked []airec.Scored
				if ranked, sungErrs[i] = airec.SimilarToSet(ctx, d, u, []int64{id}, slices.Concat(sungIDs, unknown), 10); sungErrs[i] == nil {
					ranked = slices.DeleteFunc(ranked, func(r airec.Scored) bool { return sungKeys[airec.DedupeKey(r.Title, r.Artist)] })
					sungRows[i], sungErrs[i] = exploreSongs(ctx, db, u.MemberID, ranked, sung)
				}
			}()
		}
		wg.Wait()
		if nextErr != nil {
			fail(nextErr)
			return
		}
		resp := exploreResponse{SungToday: sungSongs, SeedKind: kind, Next: next, SungSimilar: []exploreSungRow{}, KeepLists: []exploreKeepRow{}}
		for i, id := range sungSeeds {
			if sungErrs[i] != nil { // like a keep-list row: report it, drop the row
				pkg.SendToSentryWithStack(c, sungErrs[i])
				continue
			}
			if len(sungRows[i]) > 0 {
				resp.SungSimilar = append(resp.SungSimilar, exploreSungRow{SongID: id, Songs: sungRows[i]})
			}
		}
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

const sungRowLimit = 6 // rows for the most recent sung songs; each is one HNSW query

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
		var playlists []similarPlaylist
		if err == nil {
			sung := make(map[int64]bool, len(sungIDs))
			for _, s := range sungIDs {
				sung[s] = true
			}
			d, u := exploreUser(c, deps)
			songs, err = keepListRecommend(ctx, db, d, u, id, sungIDs, unknown, sung, 20)
			if err == nil {
				// the similar step is secondary: on failure keep the base songs
				mixed, pls, mixErr := mixSimilarKeepLists(ctx, db, u.MemberID, id, songs, sungIDs, unknown, sung)
				if mixErr != nil {
					pkg.SendToSentryWithStack(c, mixErr)
					pls = []similarPlaylist{}
				} else {
					songs = mixed
				}
				playlists = pls
			}
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"songs": songs, "playlists": playlists})
	}
}

type similarPlaylist struct {
	Kind      string   `json:"kind"` // "weekly" | "user"
	ID        int64    `json:"id"`
	Title     string   `json:"title"`
	Nickname  string   `json:"nickname,omitempty"`
	SongCount int      `json:"songCount"`
	Covers    []string `json:"covers"`
}

const d1Reason = "비슷한 보관함에 많이 담긴 곡"

// mixSimilarKeepLists ranks this list's taste profile against this week's playlists and other members' public lists:
// the top 2 (overlap > 0) become "similar playlists", and songs the top 5 public lists share are mixed into base at 3,6,9,12,15.
func mixSimilarKeepLists(ctx context.Context, db *sql.DB, memberID, keepListID int64, base []ExploreSong, sungIDs, unknown []int64, sung map[int64]bool) ([]ExploreSong, []similarPlaylist, error) {
	own, err := keepListSongIDs(ctx, db, keepListID)
	if err != nil {
		return nil, nil, err
	}
	mine, err := airec.Profile(ctx, db, own[:min(len(own), 50)])
	if err != nil {
		return nil, nil, err
	}
	weekly, err := game.WeeklyPlaylists(ctx, db, game.KSTDate(time.Now()))
	if err != nil {
		return nil, nil, err
	}
	lists, err := publicKeepLists(ctx, db, memberID)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]int64, len(lists))
	for i, l := range lists {
		ids[i] = l.KeepListID
	}
	profiles, err := keepListProfiles(ctx, db, ids)
	if err != nil {
		return nil, nil, err
	}
	type cand struct {
		pl      similarPlaylist
		overlap int
	}
	cands := []cand{}
	for _, w := range weekly {
		wp, err := weeklyProfile(ctx, db, w.PlaylistID)
		if err != nil {
			return nil, nil, err
		}
		cands = append(cands, cand{similarPlaylist{"weekly", w.PlaylistID, w.Title, "", w.SongCount, w.Covers}, airec.Overlap(mine, wp)})
	}
	for _, l := range lists {
		cands = append(cands, cand{similarPlaylist{"user", l.KeepListID, l.Name, l.Nickname, l.SongCount, l.Covers}, airec.Overlap(mine, profiles[l.KeepListID])})
	}
	slices.SortStableFunc(cands, func(a, b cand) int { return b.overlap - a.overlap })
	playlists := []similarPlaylist{}
	for _, c := range cands {
		if c.overlap > 0 && len(playlists) < 2 {
			playlists = append(playlists, c.pl)
		}
	}
	if len(playlists) == 0 && len(weekly) > 0 {
		w := weekly[0] // newest published
		playlists = append(playlists, similarPlaylist{"weekly", w.PlaylistID, w.Title, "", w.SongCount, w.Covers})
	}

	top := []int64{}
	for _, c := range cands {
		if c.pl.Kind == "user" && c.overlap > 0 && len(top) < 5 {
			top = append(top, c.pl.ID)
		}
	}
	if len(top) == 0 {
		return base, playlists, nil
	}
	d1, err := idQuery(ctx, db, `select ks.song_info_id from keep_song ks join song_info s on s.song_info_id = ks.song_info_id
		where ks.keep_list_id = any($1) and ks.deleted_at is null and s.deleted_at is null and ks.song_info_id <> all($2)
		group by ks.song_info_id order by count(distinct ks.keep_list_id) desc, ks.song_info_id limit 5`,
		top, slices.Concat(own, sungIDs, unknown))
	if err != nil || len(d1) == 0 {
		return base, playlists, err
	}
	ranked := make([]airec.Scored, len(d1))
	for i, id := range d1 {
		ranked[i] = airec.Scored{Candidate: airec.Candidate{SongInfoID: id}, Reasons: []string{d1Reason}}
	}
	mix, err := exploreSongs(ctx, db, memberID, ranked, sung)
	if err != nil {
		return nil, nil, err
	}
	taken := map[int64]bool{}
	for _, s := range mix {
		taken[s.SongInfoId] = true
	}
	out := slices.DeleteFunc(slices.Clone(base), func(s ExploreSong) bool { return taken[s.SongInfoId] })
	for i, s := range mix {
		at := min(3*(i+1)-1, len(out))
		out = slices.Insert(out, at, s)
	}
	return out[:min(len(out), 20)], playlists, nil
}

func weeklyProfile(ctx context.Context, db *sql.DB, playlistID int64) (map[string]int, error) {
	ids, err := idQuery(ctx, db, `select ps.song_info_id from weekly_playlist_song ps join song_info s using (song_info_id)
		where ps.weekly_playlist_id = $1 and s.deleted_at is null`, playlistID)
	if err != nil || len(ids) == 0 {
		return map[string]int{}, err
	}
	return airec.Profile(ctx, db, ids)
}

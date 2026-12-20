package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
)

// publicKeepListWhere is the one place that decides which keep lists a viewer ($1) may see in public views.
const publicKeepListWhere = `kl.is_public and kl.deleted_at is null and kl.member_id <> $1
	and (select count(*) from keep_song ks where ks.keep_list_id = kl.keep_list_id and ks.deleted_at is null) >= 3
	and not exists (select 1 from blacklist b where b.blocker_member_id = $1 and b.blocked_member_id = kl.member_id and b.deleted_at is null)
	and not exists (select 1 from keep_list_report r where r.keep_list_id = kl.keep_list_id and r.reporter_member_id = $1)`

type publicKeepList struct {
	KeepListID int64     `json:"keepListId"`
	Name       string    `json:"name"`
	Nickname   string    `json:"nickname"`
	MemberID   int64     `json:"memberId"`
	SongCount  int       `json:"songCount"`
	Likes      int       `json:"likes"`
	Liked      bool      `json:"liked"`
	Covers     []string  `json:"covers"`
	CreatedAt  time.Time `json:"-"`
}

// publicKeepLists returns every list the viewer may see, newest first.
// shortcut: 공개 보관함 전부를 메모리에서 점수 매김, 공개 보관함이 2,000개를 넘으면 미리 계산한 프로필 표로
func publicKeepLists(ctx context.Context, db *sql.DB, viewerID int64) ([]publicKeepList, error) {
	return queryPublicKeepLists(ctx, db, "", viewerID)
}

// queryPublicKeepLists adds an extra "and ..." filter (args follow $1 = viewerID) to the visibility rule.
func queryPublicKeepLists(ctx context.Context, db *sql.DB, extra string, args ...any) ([]publicKeepList, error) {
	rows, err := db.QueryContext(ctx, `select kl.keep_list_id, kl.keep_name, coalesce(m.nickname,''), kl.member_id,
		(select count(*) from keep_song where keep_list_id = kl.keep_list_id and deleted_at is null),
		(select count(*) from keep_list_like where keep_list_id = kl.keep_list_id and deleted_at is null),
		exists (select 1 from keep_list_like where keep_list_id = kl.keep_list_id and member_id = $1 and deleted_at is null),
		coalesce((select json_agg(album) from (select si.album from keep_song ks join song_info si on si.song_info_id = ks.song_info_id
			where ks.keep_list_id = kl.keep_list_id and ks.deleted_at is null and coalesce(si.album, '') <> ''
			order by ks.keep_song_id desc limit 4) t), '[]'), kl.created_at
		from keep_list kl join member m on m.member_id = kl.member_id
		where `+publicKeepListWhere+extra+` order by kl.created_at desc, kl.keep_list_id desc`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []publicKeepList{}
	for rows.Next() {
		var l publicKeepList
		var covers []byte
		if err := rows.Scan(&l.KeepListID, &l.Name, &l.Nickname, &l.MemberID, &l.SongCount, &l.Likes, &l.Liked, &covers, &l.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(covers, &l.Covers); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// keepListProfiles builds each list's genre/tag profile from its latest 50 songs, in one query.
func keepListProfiles(ctx context.Context, db *sql.DB, ids []int64) (map[int64]map[string]int, error) {
	rows, err := db.QueryContext(ctx, `select t.keep_list_id, coalesce(s.genre,''), `+airec.TagSelect()+`
		from (select keep_list_id, song_info_id, row_number() over (partition by keep_list_id order by keep_song_id desc) rn
			from keep_song where keep_list_id = any($1) and deleted_at is null) t
		join song_info s on s.song_info_id = t.song_info_id where t.rn <= 50`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]map[string]int{}
	for rows.Next() {
		var id int64
		var genre, tags string
		if err := rows.Scan(&id, &genre, &tags); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = map[string]int{}
		}
		airec.AddProfile(out[id], genre, tags)
	}
	return out, rows.Err()
}

// myProfile is the viewer's genre/tag profile from their latest 50 live keep songs across all their lists.
func myProfile(ctx context.Context, db *sql.DB, memberID int64) (map[string]int, error) {
	ids, err := idQuery(ctx, db, `select ks.song_info_id from keep_song ks join keep_list kl on kl.keep_list_id = ks.keep_list_id
		where kl.member_id = $1 and kl.deleted_at is null and ks.deleted_at is null order by ks.keep_song_id desc limit 50`, memberID)
	if err != nil || len(ids) == 0 {
		return map[string]int{}, err
	}
	return airec.Profile(ctx, db, ids)
}

// BrowsePublicKeepLists lists other members' public keep lists, by taste similarity or popularity.
func BrowsePublicKeepLists(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		sort := c.DefaultQuery("sort", "similar")
		offset, err1 := strconv.Atoi(c.DefaultQuery("offset", "0"))
		size, err2 := strconv.Atoi(c.DefaultQuery("size", "20"))
		if (sort != "similar" && sort != "popular") || err1 != nil || err2 != nil || offset < 0 || size < 1 {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid sort, offset or size", nil)
			return
		}
		size = min(size, 50)
		ctx, me := c.Request.Context(), c.GetInt64("memberId")
		lists, err := publicKeepLists(ctx, db, me) // newest first, so a stable sort keeps created_at desc as the last tiebreak
		if err != nil {
			keepListFail(c, err)
			return
		}
		score := map[int64]int{}
		if sort == "similar" {
			mine, err := myProfile(ctx, db, me)
			if err == nil && len(mine) > 0 {
				ids := make([]int64, len(lists))
				for i, l := range lists {
					ids[i] = l.KeepListID
				}
				var profiles map[int64]map[string]int
				if profiles, err = keepListProfiles(ctx, db, ids); err == nil {
					for id, p := range profiles {
						score[id] = airec.Overlap(mine, p)
					}
				}
			}
			if err != nil {
				keepListFail(c, err)
				return
			}
		}
		slices.SortStableFunc(lists, func(a, b publicKeepList) int {
			if d := score[b.KeepListID] - score[a.KeepListID]; d != 0 {
				return d
			}
			return b.Likes - a.Likes
		})
		end := min(offset+size, len(lists))
		page := []publicKeepList{}
		if offset < end {
			page = lists[offset:end]
		}
		var next any
		if end < len(lists) {
			next = end
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"lists": page, "nextOffset": next})
	}
}

// GetPublicKeepListSongs shows one public list and its songs; anything the visibility rule excludes is a 404.
func GetPublicKeepListSongs(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("keepListId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid keepListId", nil)
			return
		}
		ctx, me := c.Request.Context(), c.GetInt64("memberId")
		lists, err := queryPublicKeepLists(ctx, db, " and kl.keep_list_id = $2", me, id)
		if err != nil {
			keepListFail(c, err)
			return
		}
		if len(lists) == 0 {
			pkg.BaseResponse(c, http.StatusNotFound, "error - keep list not found", nil)
			return
		}
		ids, err := idQuery(ctx, db, `select song_info_id from keep_song where keep_list_id = $1 and deleted_at is null order by keep_song_id desc`, id)
		if err != nil {
			keepListFail(c, err)
			return
		}
		ranked := make([]airec.Scored, len(ids))
		for i, sid := range ids {
			ranked[i].SongInfoID = sid
		}
		songs, err := exploreSongs(ctx, db, me, ranked, nil)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"list": lists[0], "songs": songs})
	}
}

// reportThreshold is how many distinct reporters turn a public list private.
const reportThreshold = 3

// ReportPublicKeepList records the viewer's report and hides the list from them; the third distinct reporter makes it private.
// Re-publishing does not clear reports, so one more report after a re-publish hides it again.
func ReportPublicKeepList(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rejectGuestID(c, db) {
			return
		}
		id, err := strconv.ParseInt(c.Param("keepListId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid keepListId", nil)
			return
		}
		var req struct {
			Reason string `json:"reason"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid request", nil)
			return
		}
		if utf8.RuneCountInString(req.Reason) > 255 {
			req.Reason = string([]rune(req.Reason)[:255])
		}
		ctx, me := c.Request.Context(), c.GetInt64("memberId")
		lists, err := queryPublicKeepLists(ctx, db, " and kl.keep_list_id = $2", me, id)
		if err != nil {
			keepListFail(c, err)
			return
		}
		if len(lists) == 0 {
			pkg.BaseResponse(c, http.StatusNotFound, "error - keep list not found", nil)
			return
		}
		if err := recordReport(ctx, db, id, me, req.Reason); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"hidden": true})
	}
}

// recordReport locks the list row first so two concurrent reports are counted one after the other and cannot both miss the threshold.
func recordReport(ctx context.Context, db *sql.DB, listID, reporter int64, reason string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `select 1 from keep_list where keep_list_id = $1 for update`, listID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `insert into keep_list_report (keep_list_id, reporter_member_id, reason) values ($1,$2,$3) on conflict do nothing`, listID, reporter, reason); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `update keep_list set is_public = false where keep_list_id = $1 and is_public
		and (select count(*) from keep_list_report where keep_list_id = $1) >= $2`, listID, reportThreshold); err != nil {
		return err
	}
	return tx.Commit()
}

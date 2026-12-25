package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

// konosPerKeepListSlot and keepListSlots are the whole keep list limit rule: one list, plus one per this many different konos rated (any age).
const konosPerKeepListSlot = 5

func keepListSlots(ratedKonos int) int { return 1 + ratedKonos/konosPerKeepListSlot }

type KeepListSlots struct {
	Used         int `json:"used"`
	Allowed      int `json:"allowed"`
	RatedKonos   int `json:"ratedKonos"`
	KonosPerSlot int `json:"konosPerSlot"`
	NextSlotIn   int `json:"nextSlotIn"` // more konos to rate for the next slot
}

func memberKeepListSlots(ctx context.Context, db *sql.DB, memberID int64) (KeepListSlots, error) {
	s := KeepListSlots{KonosPerSlot: konosPerKeepListSlot}
	err := db.QueryRowContext(ctx, `select (select count(*) from keep_list where member_id = $1 and deleted_at is null),
		(select count(distinct kono_id) from kono_rating where member_id = $1)`, memberID).Scan(&s.Used, &s.RatedKonos)
	s.Allowed = keepListSlots(s.RatedKonos)
	s.NextSlotIn = konosPerKeepListSlot - s.RatedKonos%konosPerKeepListSlot
	return s, err
}

type KeepListItem struct {
	KeepListID int64    `json:"keepListId"`
	Name       string   `json:"name"`
	SongCount  int      `json:"songCount"`
	Covers     []string `json:"covers"`
	IsDefault  bool     `json:"isDefault"`
	IsPublic   bool     `json:"isPublic"`
}

type keepListBody struct {
	Name     string  `json:"name"`
	IsPublic *bool   `json:"isPublic"` // absent = old app: create false, rename leaves it
	SongIDs  []int64 `json:"songIds"`
}

// ownKeepList returns sql.ErrNoRows for a list that is missing, deleted or someone else's.
func ownKeepList(ctx context.Context, db *sql.DB, memberID, keepListID int64) (isDefault bool, err error) {
	err = db.QueryRowContext(ctx, `select keep_list_id = (select min(keep_list_id) from keep_list where member_id = $1 and deleted_at is null)
		from keep_list where keep_list_id = $2 and member_id = $1 and deleted_at is null`, memberID, keepListID).Scan(&isDefault)
	return
}

func memberKeepLists(ctx context.Context, db *sql.DB, memberID int64) ([]KeepListItem, error) {
	rows, err := db.QueryContext(ctx, `select kl.keep_list_id, kl.keep_name, kl.is_public,
		(select count(*) from keep_song where keep_list_id = kl.keep_list_id and deleted_at is null),
		coalesce((select json_agg(album) from (select si.album from keep_song ks join song_info si on si.song_info_id = ks.song_info_id
			where ks.keep_list_id = kl.keep_list_id and ks.deleted_at is null and coalesce(si.album, '') <> ''
			order by ks.keep_song_id desc limit 4) t), '[]')
		from keep_list kl where kl.member_id = $1 and kl.deleted_at is null order by kl.keep_list_id`, memberID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []KeepListItem{}
	for rows.Next() {
		var it KeepListItem
		var covers []byte
		if err := rows.Scan(&it.KeepListID, &it.Name, &it.IsPublic, &it.SongCount, &covers); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(covers, &it.Covers); err != nil {
			return nil, err
		}
		it.IsDefault = len(items) == 0
		items = append(items, it)
	}
	return items, rows.Err()
}

func keepListFail(c *gin.Context, err error) {
	pkg.SendToSentryWithStack(c, err)
	pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
}

// keepListName returns the trimmed name, or false after writing a 400.
func keepListName(c *gin.Context, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 20 {
		pkg.BaseResponse(c, http.StatusBadRequest, "error - name must be 1 to 20 characters", nil)
		return "", false
	}
	return name, true
}

// ownedKeepListParam parses :keepListId and checks ownership; false means a response was already written.
func ownedKeepListParam(c *gin.Context, db *sql.DB) (id int64, isDefault bool, ok bool) {
	memberID := c.GetInt64("memberId")
	id, err := strconv.ParseInt(c.Param("keepListId"), 10, 64)
	if err != nil {
		pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid keepListId", nil)
		return
	}
	isDefault, err = ownKeepList(c.Request.Context(), db, memberID, id)
	if errors.Is(err, sql.ErrNoRows) {
		pkg.BaseResponse(c, http.StatusNotFound, "error - keep list not found", nil)
		return
	}
	if err != nil {
		keepListFail(c, err)
		return
	}
	return id, isDefault, true
}

func respondKeepListItem(c *gin.Context, db *sql.DB, id int64) {
	items, err := memberKeepLists(c.Request.Context(), db, c.GetInt64("memberId"))
	if err != nil {
		keepListFail(c, err)
		return
	}
	for _, it := range items {
		if it.KeepListID == id {
			pkg.BaseResponse(c, http.StatusOK, "success", it)
			return
		}
	}
	pkg.BaseResponse(c, http.StatusNotFound, "error - keep list not found", nil)
}

func ListKeepLists(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID := c.GetInt64("memberId")
		if _, err := defaultKeepList(c.Request.Context(), db, memberID); err != nil {
			keepListFail(c, err)
			return
		}
		items, err := memberKeepLists(c.Request.Context(), db, memberID)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", items)
	}
}

func CreateKeepList(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req keepListBody
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}
		name, ok := keepListName(c, req.Name)
		if !ok {
			return
		}
		isPublic := req.IsPublic != nil && *req.IsPublic
		if isPublic && rejectGuestID(c, db) {
			return
		}
		memberID := c.GetInt64("memberId")
		if _, err := defaultKeepList(c.Request.Context(), db, memberID); err != nil { // the user's list must not become the default
			keepListFail(c, err)
			return
		}
		slots, err := memberKeepListSlots(c.Request.Context(), db, memberID)
		if err != nil {
			keepListFail(c, err)
			return
		}
		var id int64
		// Count checked where the row is inserted, so two creates at once cannot both pass.
		err = db.QueryRowContext(c.Request.Context(), `insert into keep_list (member_id, keep_name, is_public)
			select $1, $2, $4 where (select count(*) from keep_list where member_id = $1 and deleted_at is null) < $3 returning keep_list_id`,
			memberID, name, slots.Allowed, isPublic).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - keep list limit reached", slots)
			return
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		respondKeepListItem(c, db, id)
	}
}

func GetKeepListSlots(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID := c.GetInt64("memberId")
		if _, err := defaultKeepList(c.Request.Context(), db, memberID); err != nil { // the default list counts as used
			keepListFail(c, err)
			return
		}
		slots, err := memberKeepListSlots(c.Request.Context(), db, memberID)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", slots)
	}
}

func RenameKeepList(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, _, ok := ownedKeepListParam(c, db)
		if !ok {
			return
		}
		var req struct {
			Name     *string `json:"name"` // pointer: present-but-empty must fail validation
			IsPublic *bool   `json:"isPublic"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}
		if req.Name == nil && req.IsPublic == nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - nothing to update", nil)
			return
		}
		var name *string // nil leaves the column alone
		if req.Name != nil {
			n, ok := keepListName(c, *req.Name)
			if !ok {
				return
			}
			name = &n
		}
		if req.IsPublic != nil && *req.IsPublic && rejectGuestID(c, db) {
			return
		}
		if _, err := db.ExecContext(c.Request.Context(), `update keep_list set keep_name = coalesce($1, keep_name), is_public = coalesce($2, is_public) where keep_list_id = $3 and deleted_at is null`, name, req.IsPublic, id); err != nil {
			keepListFail(c, err)
			return
		}
		respondKeepListItem(c, db, id)
	}
}

func DeleteKeepList(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, isDefault, ok := ownedKeepListParam(c, db)
		if !ok {
			return
		}
		if isDefault {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot delete default keep list", nil)
			return
		}
		ctx := c.Request.Context()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			keepListFail(c, err)
			return
		}
		defer tx.Rollback()
		if _, err = tx.ExecContext(ctx, `update keep_song set deleted_at = now() where keep_list_id = $1 and deleted_at is null`, id); err == nil {
			_, err = tx.ExecContext(ctx, `update keep_list set deleted_at = now() where keep_list_id = $1`, id)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

func GetKeepListSongs(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if id, _, ok := ownedKeepListParam(c, db); ok {
			keepSongsPage(c, db, id)
		}
	}
}

func AddKeepListSongs(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, _, ok := ownedKeepListParam(c, db)
		if !ok {
			return
		}
		var req keepListBody
		if err := c.ShouldBindJSON(&req); err != nil || len(req.SongIDs) == 0 {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - songIds required", nil)
			return
		}
		ctx := c.Request.Context()
		var found, wanted int
		if err := db.QueryRowContext(ctx, `select count(*), (select count(distinct x) from unnest($1::bigint[]) x) from song_info where song_info_id = any($1)`, req.SongIDs).Scan(&found, &wanted); err != nil {
			keepListFail(c, err)
			return
		}
		if found != wanted {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - song not found", nil)
			return
		}
		rows, err := db.QueryContext(ctx, `insert into keep_song (keep_list_id, song_info_id, song_number)
			select $1, si.song_info_id, si.song_number from song_info si where si.song_info_id = any($2)
			and not exists (select 1 from keep_song where keep_list_id = $1 and song_info_id = si.song_info_id and deleted_at is null)
			returning song_info_id`, id, req.SongIDs)
		if err != nil {
			keepListFail(c, err)
			return
		}
		added := []string{}
		for rows.Next() {
			var sid int64
			if err = rows.Scan(&sid); err != nil {
				break
			}
			added = append(added, strconv.FormatInt(sid, 10))
		}
		rows.Close()
		if err == nil {
			err = rows.Err()
		}
		if err != nil {
			keepListFail(c, err)
			return
		}
		if len(added) > 0 {
			go logMemberAction(db, c.GetInt64("memberId"), "KEEP", 2, added...)
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

func RemoveKeepListSongs(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, _, ok := ownedKeepListParam(c, db)
		if !ok {
			return
		}
		var req keepListBody
		if err := c.ShouldBindJSON(&req); err != nil || len(req.SongIDs) == 0 {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - songIds required", nil)
			return
		}
		if _, err := db.ExecContext(c.Request.Context(), `update keep_song set deleted_at = now() where keep_list_id = $1 and song_info_id = any($2) and deleted_at is null`, id, req.SongIDs); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

func SongKeepLists(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		songID, err := strconv.ParseInt(c.Param("songId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid songId", nil)
			return
		}
		rows, err := db.QueryContext(c.Request.Context(), `select kl.keep_list_id from keep_list kl join keep_song ks on ks.keep_list_id = kl.keep_list_id
			where kl.member_id = $1 and kl.deleted_at is null and ks.deleted_at is null and ks.song_info_id = $2 order by 1`, c.GetInt64("memberId"), songID)
		if err != nil {
			keepListFail(c, err)
			return
		}
		defer rows.Close()
		ids := []int64{}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				keepListFail(c, err)
				return
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", gin.H{"keepListIds": ids})
	}
}

// defaultKeepList is the member's smallest live keep_list_id; created when none exists.
// shortcut: two first requests at once can create two lists; both are empty and the smaller one is the default, so harmless.
func defaultKeepList(ctx context.Context, db *sql.DB, memberID int64) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, `select keep_list_id from keep_list where member_id = $1 and deleted_at is null order by keep_list_id limit 1`, memberID).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	var nickname string
	if err := db.QueryRowContext(ctx, `select coalesce(nickname,'') from member where member_id = $1`, memberID).Scan(&nickname); err != nil {
		return 0, err
	}
	err = db.QueryRowContext(ctx, `insert into keep_list (member_id, keep_name) values ($1, $2) returning keep_list_id`, memberID, firstListName(nickname)).Scan(&id)
	return id, err
}

// keptSongSet is the song ids in any of the member's live keep lists (live keep_song only).
func keptSongSet(ctx context.Context, db *sql.DB, memberID int64) (map[int64]bool, error) {
	rows, err := db.QueryContext(ctx, `select ks.song_info_id from keep_song ks join keep_list kl on kl.keep_list_id = ks.keep_list_id
		where kl.member_id = $1 and kl.deleted_at is null and ks.deleted_at is null`, memberID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	set := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		set[id] = true
	}
	return set, rows.Err()
}

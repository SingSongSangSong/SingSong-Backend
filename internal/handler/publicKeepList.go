package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"SingSong-Server/internal/airec"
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
	rows, err := db.QueryContext(ctx, `select kl.keep_list_id, kl.keep_name, coalesce(m.nickname,''), kl.member_id,
		(select count(*) from keep_song where keep_list_id = kl.keep_list_id and deleted_at is null),
		(select count(*) from keep_list_like where keep_list_id = kl.keep_list_id and deleted_at is null),
		exists (select 1 from keep_list_like where keep_list_id = kl.keep_list_id and member_id = $1 and deleted_at is null),
		coalesce((select json_agg(album) from (select si.album from keep_song ks join song_info si on si.song_info_id = ks.song_info_id
			where ks.keep_list_id = kl.keep_list_id and ks.deleted_at is null and coalesce(si.album, '') <> ''
			order by ks.keep_song_id desc limit 4) t), '[]'), kl.created_at
		from keep_list kl join member m on m.member_id = kl.member_id
		where `+publicKeepListWhere+` order by kl.created_at desc, kl.keep_list_id desc`, viewerID)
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

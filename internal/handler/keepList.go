package handler

import (
	"context"
	"database/sql"
	"errors"
)

// defaultKeepList is the member's smallest live keep_list_id; created when none exists.
// shortcut: two first requests at once can create two lists; both are empty and the smaller one is the default, so harmless.
func defaultKeepList(ctx context.Context, db *sql.DB, memberID int64) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, `select keep_list_id from keep_list where member_id = $1 and deleted_at is null order by keep_list_id limit 1`, memberID).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	err = db.QueryRowContext(ctx, `insert into keep_list (member_id, keep_name) select member_id, coalesce(nickname,'') || '의 플레이리스트' from member where member_id = $1 returning keep_list_id`, memberID).Scan(&id)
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

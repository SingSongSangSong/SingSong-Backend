package router_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

// seedMember는 member 1 한 명만 넣는다. 이후 ID는 모두 identity 첫 값(1)이다.
func seedMember(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`insert into member (nickname, email, gender, birthyear, provider)
		values ('tester1', 't1@example.com', 'MALE', 1998, 'KAKAO')`)
	require.NoError(t, err)
}

// seedAll은 member 2명, 곡 30개(1~25 ballads, 26~30 tj_score NULL), 보관함 1개(곡 4개),
// 게시글 1개, 곡 댓글 1개, 글 댓글 1개(+곡 1개), app_version, song_review_option 2행을 넣는다.
func seedAll(t *testing.T, db *sql.DB) {
	t.Helper()
	seedMember(t, db)
	stmts := []string{
		`insert into member (nickname, email, gender, birthyear, provider) values ('tester2', 't2@example.com', 'FEMALE', 1995, 'KAKAO')`,
		`insert into song_info (song_name, artist_name, song_number, ballads, tj_score, popularity, year, genre, melon_likes, tagged_at)
			select '노래' || i, '가수' || i, 1000 + i, i <= 25,
			       case when i <= 25 then 90 + (i % 10)::real / 10 end, i, 2020, '발라드', i * 10, now()
			from generate_series(1, 30) i`,
		`insert into keep_list (member_id, keep_name) values (1, 'keep')`,
		`insert into keep_song (keep_list_id, song_info_id, song_number) select 1, i, 1000 + i from generate_series(1, 4) i`,
		`insert into post (board_id, member_id, title, content, likes) values (1, 1, '제목', '내용', 0)`,
		`insert into post_song (post_id, song_info_id) values (1, 1)`,
		`insert into comment (song_info_id, member_id, content) values (1, 2, '곡 댓글')`,
		`insert into post_comment (post_id, member_id, content, likes) values (1, 2, '글 댓글', 0)`,
		`insert into post_comment_song (post_comment_id, song_info_id) values (1, 2)`,
		`insert into app_version (platform, latest_version, force_update_version, update_url) values ('ios', '1.5.8', '1.0.0', 'https://example.com')`,
		`insert into song_review_option (title, enum) values ('좋아요', 'GOOD'), ('별로예요', 'BAD')`,
	}
	for _, s := range stmts {
		_, err := db.Exec(s)
		require.NoError(t, err, s)
	}
}

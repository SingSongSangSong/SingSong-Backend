package game

import (
	"database/sql"
	"fmt"
	"testing"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// addPlaylist inserts a playlist with songs; album "" means a non-http cover, deleted marks the song deleted.
type plSong struct {
	album   string
	deleted bool
}

func addPlaylist(t *testing.T, db *sql.DB, title, publishOn string, songs ...plSong) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into weekly_playlist (title, description, publish_on) values ($1,'소개',$2) returning weekly_playlist_id`,
		title, publishOn).Scan(&id))
	for i, s := range songs {
		var sid int64
		require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, album, song_number, deleted_at)
			values ($1,$2,$3,$4, case when $5 then now() end) returning song_info_id`,
			fmt.Sprintf("%s곡%d", title, i), "가수", s.album, 100+i, s.deleted).Scan(&sid))
		_, err := db.Exec(`insert into weekly_playlist_song values ($1,$2,$3)`, id, sid, i+1)
		require.NoError(t, err)
	}
	return id
}

func TestWeeklyPlaylists(t *testing.T) {
	db := pkg.NewTestPG(t)
	addPlaylist(t, db, "지난주", "2026-12-14", plSong{album: "http://a"})
	addPlaylist(t, db, "이번주", "2026-12-21",
		plSong{album: "http://1"}, plSong{album: ""}, plSong{album: "http://2", deleted: true},
		plSong{album: "http://3"}, plSong{album: "http://4"})
	addPlaylist(t, db, "다음주", "2026-12-28", plSong{album: "http://b"})

	got, err := WeeklyPlaylists(ctx, db, "2026-12-21")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "이번주", got[0].Title)
	assert.Equal(t, "2026-12-21", got[0].PublishOn)
	assert.Equal(t, "소개", got[0].Description)
	assert.Equal(t, 4, got[0].SongCount) // deleted song excluded
	assert.Equal(t, []string{"http://1", "http://3", "http://4"}, got[0].Covers)
	assert.Equal(t, "지난주", got[1].Title)
	assert.Equal(t, [2]string{"", ""}, [2]string{got[0].TitleEn, got[0].DescriptionEn})
	_, err = db.Exec(`update weekly_playlist set title_en = 'This week', description_en = 'Hello' where title = '이번주'`)
	require.NoError(t, err)
	got, err = WeeklyPlaylists(ctx, db, "2026-12-21")
	require.NoError(t, err)
	assert.Equal(t, [2]string{"This week", "Hello"}, [2]string{got[0].TitleEn, got[0].DescriptionEn})
	one, err := WeeklyPlaylist(ctx, db, got[0].PlaylistID, "2026-12-21")
	require.NoError(t, err)
	assert.Equal(t, [2]string{"This week", "Hello"}, [2]string{one.TitleEn, one.DescriptionEn})

	for i := 0; i < 13; i++ {
		addPlaylist(t, db, fmt.Sprintf("옛날%d", i), fmt.Sprintf("2025-01-%02d", i+1))
	}
	got, err = WeeklyPlaylists(ctx, db, "2026-12-21")
	require.NoError(t, err)
	assert.Len(t, got, 12)
	assert.Equal(t, 0, got[2].SongCount)
	assert.Equal(t, []string{}, got[2].Covers)
}

func TestWeeklyPlaylist(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addPlaylist(t, db, "이번주", "2026-12-21",
		plSong{album: "http://1"}, plSong{album: "http://2", deleted: true}, plSong{album: "http://3"})
	future := addPlaylist(t, db, "다음주", "2026-12-28", plSong{album: "http://b"})

	got, err := WeeklyPlaylist(ctx, db, id, "2026-12-21")
	require.NoError(t, err)
	assert.Equal(t, "이번주", got.Title)
	require.Len(t, got.Songs, 2)
	assert.Equal(t, "이번주곡0", got.Songs[0].Title)
	assert.Equal(t, "이번주곡2", got.Songs[1].Title)
	assert.Equal(t, 100, got.Songs[0].SongNumber)

	_, err = WeeklyPlaylist(ctx, db, future, "2026-12-21")
	assert.ErrorIs(t, err, ErrPlaylistNotFound)
	_, err = WeeklyPlaylist(ctx, db, 999999, "2026-12-21")
	assert.ErrorIs(t, err, ErrPlaylistNotFound)
}

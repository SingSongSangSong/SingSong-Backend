package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var cardSeq int

func addCardSong(t *testing.T, db *sql.DB, artist, genre string) int64 {
	t.Helper()
	cardSeq++
	var id int64
	require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, genre, album, song_number) values ($1,$2,$3,'앨범',$4) returning song_info_id`,
		fmt.Sprintf("카드곡%d", cardSeq), artist, genre, 800000+cardSeq).Scan(&id))
	return id
}

// seedCard: A sung twice (ballad, X), B kept only (dance, Y), C kept in two lists ("발라드, R&B", X).
func seedCard(t *testing.T, db *sql.DB) (m, a, b, c int64) {
	m = addQuizMember(t, db, "card@test.com")
	a = addCardSong(t, db, "X", "발라드")
	b = addCardSong(t, db, "Y", "댄스")
	c = addCardSong(t, db, "X", "발라드, R&B")
	addAction(t, db, m, a, "SING")
	addAction(t, db, m, a, "SING")
	l1, l2 := addKeepList(t, db, m, "1"), addKeepList(t, db, m, "2")
	addKeepSongRow(t, db, l1, b)
	addKeepSongRow(t, db, l1, c)
	addKeepSongRow(t, db, l2, c)
	return
}

func TestCardStatsScoring(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, a, _, _ := seedCard(t, db)
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.True(t, s.Ready)
	require.Len(t, s.TopSongs, 3)
	assert.Equal(t, a, s.TopSongs[0].SongID)
	assert.Equal(t, "앨범", s.TopSongs[0].Album)
	assert.Equal(t, []string{"X", "Y"}, s.Artists) // X = 6+1, Y = 1
	assert.Equal(t, 1, s.SungCount)
	assert.Equal(t, 2, s.KeptCount)
}

func TestCardStatsGenreRatios(t *testing.T) {
	db := pkg.NewTestPG(t)
	m, _, _, _ := seedCard(t, db)
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.Equal(t, []CardGenre{{"발라드", 0.78}, {"R&B", 0.11}, {"댄스", 0.11}}, s.Genres)
}

func TestCardStatsExcludesUnknownAndDeleted(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addQuizMember(t, db, "card2@test.com")
	unk := addCardSong(t, db, "X", "발라드")
	del := addCardSong(t, db, "X", "발라드")
	gone := addCardSong(t, db, "X", "발라드")
	for _, id := range []int64{unk, del, gone} {
		addAction(t, db, m, id, "SING")
	}
	addAction(t, db, m, unk, "UNKNOWN")
	_, err := db.Exec(`update song_info set deleted_at = now() where song_info_id = $1`, del)
	require.NoError(t, err)
	_, err = db.Exec(`update member_action set deleted_at = now() where song_info_id = $1`, gone)
	require.NoError(t, err)
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.False(t, s.Ready)
	assert.NotNil(t, s.Genres)
	assert.NotNil(t, s.Artists)
	assert.NotNil(t, s.TopSongs)
	assert.Len(t, s.Genres, 0)
	assert.Len(t, s.Artists, 0)
	assert.Len(t, s.TopSongs, 0)
	assert.Equal(t, 0, s.SungCount+s.KeptCount)
}

func TestCardStatsFewSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addQuizMember(t, db, "card3@test.com")
	addAction(t, db, m, addCardSong(t, db, "X", "발라드"), "SING")
	addAction(t, db, m, addCardSong(t, db, "X", "발라드"), "SING")
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.False(t, s.Ready)
}

func TestCardStatsEmptyGenresHidden(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addQuizMember(t, db, "card4@test.com")
	for i := 0; i < 3; i++ {
		addAction(t, db, m, addCardSong(t, db, "X", ""), "SING")
	}
	s, err := cardStats(context.Background(), db, m)
	require.NoError(t, err)
	assert.True(t, s.Ready)
	assert.NotNil(t, s.Genres)
	assert.Len(t, s.Genres, 0)
}

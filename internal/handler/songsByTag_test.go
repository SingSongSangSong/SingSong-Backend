package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQuerySongsByTagNullScore(t *testing.T) {
	db := pkg.NewTestPG(t)
	// A: ballads, tj_score NULL. B: ballads, tj_score 5. C: not ballads.
	for i, r := range []struct {
		name    string
		ballads bool
		score   any
	}{{"A", true, nil}, {"B", true, 5}, {"C", false, 9}} {
		_, err := db.Exec(`insert into song_info(song_name, artist_name, song_number, ballads, tj_score) values ($1,'x',$2,$3,$4)`, r.name, 1000+i, r.ballads, r.score)
		require.NoError(t, err)
	}
	got, err := querySongsByTag(context.Background(), db, 1, "ballads", 20, 0)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "B", got[0].SongName)
	require.Equal(t, "A", got[1].SongName)
}

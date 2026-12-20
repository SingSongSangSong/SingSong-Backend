package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"encoding/json"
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
	got, err := querySongsByTag(context.Background(), db, 1, "ballads", 20, 0, false)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "B", got[0].SongName)
	require.Equal(t, "A", got[1].SongName)
}

func TestQuerySongsByTagPopularByMelonLikes(t *testing.T) {
	db := pkg.NewTestPG(t)
	// all ballads. B tops the recommend order (tj_score) but has no Melon likes.
	for i, r := range []struct {
		name  string
		likes any
		score any
	}{{"A", 10, nil}, {"B", nil, 50}, {"C", 100, nil}} {
		_, err := db.Exec(`insert into song_info(song_name, artist_name, song_number, ballads, melon_likes, tj_score) values ($1,'x',$2,true,$3,$4)`, r.name, 1000+i, r.likes, r.score)
		require.NoError(t, err)
	}
	names := func(popular bool) []string {
		got, err := querySongsByTag(context.Background(), db, 1, "ballads", 20, 0, popular)
		require.NoError(t, err)
		out := []string{}
		for _, s := range got {
			out = append(out, s.SongName)
		}
		return out
	}
	require.Equal(t, "B", names(false)[0], "recommend order is unchanged")
	require.Equal(t, []string{"C", "A", "B"}, names(true), "most Melon likes first, no likes last")
}

func TestRefreshRecommendationV2Sort(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i, r := range []struct {
		name  string
		likes any
		score any
	}{{"A", 10, 50}, {"C", 100, nil}} {
		_, err := db.Exec(`insert into song_info(song_name, artist_name, song_number, ballads, melon_likes, tj_score) values ($1,'x',$2,true,$3,$4)`, r.name, 1000+i, r.likes, r.score)
		require.NoError(t, err)
	}
	first := func(body string) string {
		c, rec := pkg.NewTestGinContext("POST", "/recommend/refresh", body)
		memberCtx(1)(c)
		RefreshRecommendationV2(db)(c)
		require.Equal(t, 200, rec.Code, rec.Body.String())
		var out struct {
			Data struct{ Songs []struct{ SongName string } }
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		require.NotEmpty(t, out.Data.Songs)
		return out.Data.Songs[0].SongName
	}
	require.Equal(t, "A", first(`{"tag":"발라드송","page":1}`), "no sort: recommend order, old apps unchanged")
	require.Equal(t, "C", first(`{"tag":"발라드송","page":1,"sort":"popular"}`))
}

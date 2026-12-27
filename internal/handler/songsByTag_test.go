package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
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
	got, err := querySongsByTag(context.Background(), db, 1, "ballads", 20, 0, songFilter{})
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
		got, err := querySongsByTag(context.Background(), db, 1, "ballads", 20, 0, songFilter{Popular: popular})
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
		RefreshRecommendationV2(db, nil)(c)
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

func TestRefreshRecommendationV2Filters(t *testing.T) {
	db := pkg.NewTestPG(t)
	// all ballads: A male 2015, B MR of A, C female 1998, D mixed 2003, E no gender 2021
	for i, r := range []struct {
		name, gender string
		mr           bool
		year         int
	}{{"A", "남성", false, 2015}, {"B", "남성", true, 2015}, {"C", "여성", false, 1998}, {"D", "혼성", false, 2003}, {"E", "", false, 2021}} {
		_, err := db.Exec(`insert into song_info(song_name, artist_name, song_number, ballads, is_mr, artist_gender, year, melon_likes) values ($1,'x',$2,true,$3,nullif($4,''),$5,$6)`,
			r.name, 1000+i, r.mr, r.gender, r.year, 100-i)
		require.NoError(t, err)
	}
	names := func(body string) []string {
		c, rec := pkg.NewTestGinContext("POST", "/recommend/refresh", body)
		memberCtx(1)(c)
		RefreshRecommendationV2(db, nil)(c)
		require.Equal(t, 200, rec.Code, rec.Body.String())
		var out struct {
			Data struct{ Songs []struct{ SongName string } }
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		got := []string{}
		for _, s := range out.Data.Songs {
			got = append(got, s.SongName)
		}
		return got
	}
	base := `{"tag":"발라드송","page":1,"sort":"popular"`
	require.Equal(t, []string{"A", "B", "C", "D", "E"}, names(base+`}`), "no filter: everything")
	require.Equal(t, []string{"A", "C", "D", "E"}, names(base+`,"noMr":true}`))
	require.Equal(t, []string{"A", "B"}, names(base+`,"gender":"male"}`))
	require.Equal(t, []string{"C"}, names(base+`,"gender":"female"}`))
	require.Equal(t, []string{"D"}, names(base+`,"gender":"mixed"}`))
	require.Equal(t, []string{"D"}, names(base+`,"decade":2000}`))
	require.Equal(t, []string{"C"}, names(base+`,"decade":1990,"gender":"female","noMr":true}`))
}

func TestRefreshRecommendationV2RemembersTag(t *testing.T) {
	db := pkg.NewTestPG(t)
	open := func(rdb *redis.Client, member int64, body string) {
		c, rec := pkg.NewTestGinContext("POST", "/recommend/refresh", body)
		memberCtx(member)(c)
		RefreshRecommendationV2(db, rdb)(c)
		require.Equal(t, 200, rec.Code, rec.Body.String())
	}
	dead := redis.NewClient(&redis.Options{Addr: "localhost:1", MaxRetries: -1})
	open(dead, 1, `{"tag":"발라드송","page":1}`)
	require.Equal(t, "", lastTag(t.Context(), dead, 1), "no Redis: the home just goes without a genre")

	// Redis takes the connection and never answers: the list must not wait for it
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	start := time.Now()
	open(redis.NewClient(&redis.Options{Addr: l.Addr().String()}), 1, `{"tag":"발라드송","page":1}`)
	require.Less(t, time.Since(start), 2*time.Second)

	rdb := pkg.NewTestRedis(t)
	remembers := func(want, msg string) {
		t.Helper()
		require.Eventually(t, func() bool { return lastTag(t.Context(), rdb, 1) == want }, 2*time.Second, 5*time.Millisecond, msg)
	}
	open(rdb, 1, `{"tag":"발라드송","page":1}`)
	remembers("ballads", "opening the list counts")
	open(rdb, 1, `{"tag":"밴드송","page":2}`)
	time.Sleep(50 * time.Millisecond) // the save runs beside the request
	remembers("ballads", "scrolling does not count")
	open(rdb, 1, `{"tag":"밴드송"}`)
	remembers("band", "no page means page 1")
	require.InDelta(t, 30*24*time.Hour, rdb.TTL(t.Context(), "last_tag:1").Val(), float64(time.Minute))
	open(rdb, 0, `{"tag":"밴드송","page":1}`)
	time.Sleep(50 * time.Millisecond)
	require.Equal(t, "", lastTag(t.Context(), rdb, 0), "no member: visitors must not share a genre")
}

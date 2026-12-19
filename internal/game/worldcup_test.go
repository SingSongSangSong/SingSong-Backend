package game

import (
	"database/sql"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWinnerOf(t *testing.T) {
	w := []int{0, 2, 4, 6, 8, 10, 12, 14, 0, 4, 8, 12, 0, 8, 8}
	got, ok := WinnerOf(16, w)
	assert.True(t, ok)
	assert.Equal(t, 8, got)
	_, ok = WinnerOf(16, append(slices.Clone(w[:14]), 3)) // 결승에 없는 3
	assert.False(t, ok)
	_, ok = WinnerOf(16, w[:14])
	assert.False(t, ok)
	bad := slices.Clone(w)
	bad[0] = 2 // 0 vs 1 판에 2
	_, ok = WinnerOf(16, bad)
	assert.False(t, ok)
	_, ok = WinnerOf(16, append(slices.Clone(w[:14]), 99))
	assert.False(t, ok)
	_, ok = WinnerOf(15, w)
	assert.False(t, ok)
}

func seedSong(t *testing.T, db *sql.DB, no int, title, artist, tagCol string, likes int, mr bool) {
	t.Helper()
	q := fmt.Sprintf(`insert into song_info (song_name, artist_name, album, melon_likes, song_number, is_mr, %s)
		values ($1,$2,$3,$4,$5,$6,true)`, tagCol)
	_, err := db.Exec(q, title, artist, fmt.Sprintf("http://img/%d", no), likes, no, mr)
	require.NoError(t, err)
}

func TestDrawEntries(t *testing.T) {
	db := pkg.NewTestPG(t)
	n := 0
	add := func(title, artist, col string, likes int, mr bool) {
		n++
		seedSong(t, db, n, title, artist, col, likes, mr)
	}
	for i := 0; i < 37; i++ {
		add(fmt.Sprintf("곡%d", i), fmt.Sprintf("가수%d", i), "ballads", 1000-i, false)
	}
	for i := 0; i < 3; i++ { // 한 가수 3곡
		add(fmt.Sprintf("솔로곡%d", i), "다작가", "ballads", 5000-i, false)
	}
	add("곡0", "가수0", "ballads", 99999, true) // 같은 제목·가수 MR 줄
	for i := 0; i < 10; i++ {
		add(fmt.Sprintf("캐롤%d", i), fmt.Sprintf("캐롤가수%d", i), "carol", 100, false)
	}
	for _, a := range []string{"A(Feat.B)", "C, D", "E & F"} {
		add("협업곡", a, "ballads", 80000, false)
	}

	got, err := DrawEntries(ctx, db, "ballads", rand.New(rand.NewSource(1)))
	require.NoError(t, err)
	require.Len(t, got, EntryCount)
	keys, artists := map[string]bool{}, map[string]int{}
	for _, e := range got {
		keys[e.Key] = true
		artists[e.Artist]++
		assert.NotEmpty(t, e.Album)
	}
	assert.Len(t, keys, EntryCount)
	for a, c := range artists {
		assert.LessOrEqual(t, c, 2, a)
	}
	for _, e := range got {
		var mr bool
		require.NoError(t, db.QueryRow(`select is_mr from song_info where song_info_id=$1`, e.SongID).Scan(&mr))
		assert.False(t, mr)
	}

	_, err = DrawEntries(ctx, db, "carol", rand.New(rand.NewSource(1)))
	assert.ErrorIs(t, err, ErrTooFew)
	_, err = DrawEntries(ctx, db, "nope'; drop table song_info;--", rand.New(rand.NewSource(1)))
	assert.ErrorIs(t, err, ErrUnknownTheme)

	ts, err := Themes(ctx, db)
	require.NoError(t, err)
	require.NotEmpty(t, ts)
	assert.Equal(t, ArtistTheme, ts[0].Key)
	assert.Equal(t, "가수 월드컵", ts[0].Name)
	var tk []string
	for _, th := range ts {
		tk = append(tk, th.Key)
		assert.NotEmpty(t, th.Cover)
	}
	assert.Contains(t, tk, "ballads")
	assert.NotContains(t, tk, "carol")
	for _, th := range ts {
		if th.Key == "ballads" {
			assert.Equal(t, "발라드 월드컵", th.Name)
		}
	}

	arts, err := DrawEntries(ctx, db, ArtistTheme, rand.New(rand.NewSource(2)))
	require.NoError(t, err)
	require.Len(t, arts, EntryCount)
	for _, e := range arts {
		assert.Equal(t, e.Artist, e.Key)
		assert.NotRegexp(t, `[(,&]`, e.Artist)
		var best int
		require.NoError(t, db.QueryRow(`select max(melon_likes) from song_info where artist_name=$1 and not is_mr`, e.Artist).Scan(&best))
		var likes int
		require.NoError(t, db.QueryRow(`select melon_likes from song_info where song_info_id=$1`, e.SongID).Scan(&likes))
		assert.Equal(t, best, likes)
	}
}

func TestWorldcupStatsLatestPlayOnly(t *testing.T) {
	db := pkg.NewTestPG(t)
	var a, b int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, nickname) values ('a','kakao','a') returning member_id`).Scan(&a))
	require.NoError(t, db.QueryRow(`insert into member (email, provider, nickname) values ('b','kakao','b') returning member_id`).Scan(&b))
	entries := `[{"key":"X","title":"x"},{"key":"Y","title":"y"}]`
	play := func(m int64, key string, minute int) {
		_, err := db.Exec(`insert into worldcup_play (member_id, theme, entries, winners, winner_key, finished_at)
			values ($1,'ballads',$2,'[]',$3, now() + $4 * interval '1 minute')`, m, entries, key, minute)
		require.NoError(t, err)
	}
	play(a, "X", 1)
	play(a, "X", 2)
	play(a, "X", 3)
	play(a, "Y", 4)
	play(b, "X", 1)
	_, err := db.Exec(`insert into worldcup_play (member_id, theme, entries) values ($1,'ballads',$2)`, b, entries) // 안 끝난 판
	require.NoError(t, err)

	top, err := TopWinners(ctx, db, "ballads", 10)
	require.NoError(t, err)
	require.Len(t, top, 2)
	assert.Equal(t, 1, top[0].Wins)
	assert.Equal(t, 1, top[1].Wins)
	assert.ElementsMatch(t, []string{"X", "Y"}, []string{top[0].Key, top[1].Key})
	assert.Equal(t, "x", map[string]string{top[0].Key: top[0].Title, top[1].Key: top[1].Title}["X"])

	rate, wins, err := WinStats(ctx, db, "ballads", "X")
	require.NoError(t, err)
	assert.Equal(t, 1, wins)
	assert.Equal(t, 0.5, rate)
	rate, wins, err = WinStats(ctx, db, "ballads", "nobody")
	require.NoError(t, err)
	assert.Equal(t, 0, wins)
	assert.Equal(t, 0.0, rate)
}

func TestThemesUseDistinctCovers(t *testing.T) {
	db := pkg.NewTestPG(t)
	// one hit song tops every theme it is tagged with; each theme also has its own songs
	n := 0
	ins := func(title, artist, cols string, likes int) {
		n++
		_, err := db.Exec(fmt.Sprintf(`insert into song_info (song_name, artist_name, album, melon_likes, song_number, %s)
			values ($1,$2,$3,$4,$5,%s)`, cols, strings.TrimSuffix(strings.Repeat("true,", strings.Count(cols, ",")+1), ",")),
			title, artist, fmt.Sprintf("http://img/%d", n), likes, n)
		require.NoError(t, err)
	}
	ins("봄날", "히트가수", "ballads, classics", 99999)
	for i := 0; i < EntryCount; i++ {
		ins(fmt.Sprintf("발라드%d", i), fmt.Sprintf("발라드가수%d", i), "ballads", 1000-i)
		ins(fmt.Sprintf("명곡%d", i), fmt.Sprintf("명곡가수%d", i), "classics", 1000-i)
	}

	ts, err := Themes(ctx, db)
	require.NoError(t, err)
	covers := map[string]string{}
	for _, th := range ts {
		if prev, dup := covers[th.Cover]; dup {
			t.Errorf("%s and %s share cover %s", prev, th.Key, th.Cover)
		}
		covers[th.Cover] = th.Key
	}
	assert.GreaterOrEqual(t, len(ts), 3) // artist, classics, ballads
}

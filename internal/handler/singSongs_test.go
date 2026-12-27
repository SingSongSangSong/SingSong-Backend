package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSingSlug(t *testing.T) {
	for name, want := range map[string]string{"(G)I-DLE": "gidle", "TOMORROW X TOGETHER": "tomorrowxtogether", "세븐틴": "", "Kim 광석": "", "10CM": "10cm", "Beyoncé": "beyoncé", "": ""} {
		assert.Equal(t, want, singSlug(name), name)
	}
}

func TestSingSongTitles(t *testing.T) {
	for _, tc := range []struct{ name, en, roman, title, sub string }{
		{"봄날", "Spring Day", "bomnal", "Spring Day", "봄날 (bomnal)"},
		{"봄날", "Spring Day", "", "Spring Day", "봄날"},
		{"봄날", "", "bomnal", "bomnal", "봄날"},
		{"봄날", "", "", "봄날", ""},
		{"Dynamite", "", "", "Dynamite", ""},
		{"작은 시(Boy With Luv)", "Boy With Luv", "jageun si(Boy With Luv)", "Boy With Luv", "작은 시(Boy With Luv) (jageun si)"},
	} {
		title, sub := singTitle(tc.name, tc.en, tc.roman)
		assert.Equal(t, []string{tc.title, tc.sub}, []string{title, sub}, tc)
	}
}

func TestSingArtistsAndSongs(t *testing.T) {
	db, ctx := pkg.NewTestPG(t), t.Context()
	add := func(number int, name, artist string, likes int, artistEn string) int64 {
		id := addNamedSong(t, db, name, artist, number, likes)
		if artistEn != "" {
			_, err := db.Exec(`insert into song_foreign_name (song_info_id, name_roman, artist_en) values ($1, 'r', $2)`, id, artistEn)
			require.NoError(t, err)
		}
		return id
	}
	spring := add(1, "봄날", "방탄소년단", 900, "BTS")
	add(2, "Dynamite", "방탄소년단", 800, "BTS")
	remix := add(12, "Butter(Holiday Remix)", "방탄소년단", 551, "BTS")
	butter := add(3, "Butter", "방탄소년단(Feat.Megan Thee Stallion)", 550, "BTS") // 리믹스의 좋아요가 더 많아도 원곡 번호를 보인다
	idle := add(13, "TOMBOY", "(여자)아이들", 400, "i-dle")
	add(14, "Wife", "(여자) 아이들(Feat.X)", 300, "")
	add(4, "MR 곡", "방탄소년단", 9999, "")
	add(5, "라이브", "방탄소년단", 9999, "")
	gone := add(6, "지운 곡", "방탄소년단", 9999, "")
	add(7, "Fake Love", "BTS(Remix)", 10, "")
	add(8, "Who", "방탄소년단(Feat.Lauv)", 600, "")
	collab := add(9, "My Universe", "Coldplay,방탄소년단", 500, "")
	pop := add(10, "Yellow", "Coldplay", 9000, "")
	add(11, "이름 없는 곡", "이름없는가수", 5, "")
	for q, n := range map[string]int{"update song_info set is_mr = true where song_number = $1": 4, "update song_info set is_live = true where song_number = $1": 5,
		"update song_info set deleted_at = now() where song_number = $1": 6, "update song_info set country = 'ENG' where song_number = $1": 10} {
		_, err := db.Exec(q, n)
		require.NoError(t, err)
	}

	artists, err := loadSingArtists(ctx, db)
	require.NoError(t, err)
	bts := artists.bySlug["bts"]
	require.NotNil(t, bts)
	require.NotNil(t, artists.bySlug["idle"])
	assert.Equal(t, "BTS", bts.Name)
	assert.ElementsMatch(t, []string{"방탄소년단", "bts"}, bts.Keys)
	assert.True(t, bts.KPop)
	assert.False(t, artists.bySlug["coldplay"].KPop)
	assert.Equal(t, []string{"coldplay", "bts"}, []string{artists.list[0].Slug, artists.list[1].Slug}, "좋아요 합 순")
	assert.Len(t, artists.list, 3, "영어로 적을 수 없는 가수와 여럿이 부른 이름은 뺀다")

	numbers := func(songs []singSong, err error) (out []int) {
		require.NoError(t, err)
		for _, s := range songs {
			out = append(out, s.Number)
		}
		return out
	}
	assert.Equal(t, []int{13, 14}, numbers(artistSing(ctx, db, artists, artists.bySlug["idle"])), "괄호로 시작하는 이름")
	assert.Equal(t, []int{1, 2, 8, 3, 9, 7}, numbers(artistSing(ctx, db, artists, bts)))
	assert.Equal(t, []int{1, 2, 8, 3, 9, 13, 14, 7, 11}, numbers(popularSing(ctx, db, artists, "KOR")), "나라가 빈 곡은 한글이 있거나 라틴 이름이어도 가요로 본다")
	assert.Equal(t, []int{10}, numbers(popularSing(ctx, db, artists, "ENG")))
	assert.Equal(t, []int{9, 1}, numbers(pickSing(ctx, db, artists, []int64{collab, gone, spring, 999})), "순서대로, 없는 곡은 뺀다")
	assert.Equal(t, []int{12, 3}, numbers(pickSing(ctx, db, artists, []int64{remix, butter})), "직접 고른 두 판은 합치지 않는다")
	find := func(q string) (titles, singers []int) {
		f, err := findSing(ctx, db, artists, q)
		return numbers(f.Titles, err), numbers(f.Artists, err)
	}
	titles, singers := find("봄날")
	assert.Equal(t, []int{1}, titles)
	assert.Empty(t, singers)
	titles, singers = find("bts")
	assert.Empty(t, titles)
	assert.Equal(t, []int{1, 2, 8, 3, 7, 9}, singers, "찾기도 원곡 번호를 보인다")
	titles, singers = find("MR 곡")
	assert.Empty(t, append(titles, singers...), "반주는 찾기에 나오지 않는다")

	songs, err := pickSing(ctx, db, artists, []int64{spring, collab, pop})
	require.NoError(t, err)
	assert.Equal(t, singSong{ID: spring, Number: 1, Title: "r", Sub: "봄날", Artist: "BTS", ArtistSlug: "bts"}, songs[0])
	assert.Equal(t, []string{"coldplay", "Coldplay,방탄소년단"}, []string{songs[1].ArtistSlug, songs[1].Artist})
	assert.Equal(t, "coldplay", songs[2].ArtistSlug)
	songs, err = artistSing(ctx, db, artists, artists.bySlug["idle"])
	require.NoError(t, err)
	assert.Equal(t, idle, songs[0].ID)
	assert.Equal(t, "i-dle", songs[1].Artist, "영어 이름이 빈 곡도 가수의 영어 이름으로")
}

// 검색어가 가수 이름이면 가수 칸이 위로 온다. 이름이 같은 더 유명한 노래가 있으면 노래가 먼저다.
func TestFindSingArtistFirst(t *testing.T) {
	db, ctx := pkg.NewTestPG(t), t.Context()
	addNamedSong(t, db, "Ditto", "NewJeans", 1, 1000)
	addNamedSong(t, db, "Unknown", "Ditto", 2, 5)
	addNamedSong(t, db, "Whatever", "Oasis", 3, 1000)
	addNamedSong(t, db, "Oasis", "Crush", 4, 500)
	addNamedSong(t, db, "BTS Cypher", "방탄소년단", 5, 9000)
	bts := addNamedSong(t, db, "봄날", "방탄소년단", 6, 100)
	_, err := db.Exec(`insert into song_foreign_name (song_info_id, name_en, artist_en) values ($1, 'Spring Day', 'BTS')`, bts)
	require.NoError(t, err)
	artists, err := loadSingArtists(ctx, db)
	require.NoError(t, err)
	for q, want := range map[string]struct {
		slug  string
		first bool
	}{
		"ditto": {"ditto", false}, "Oasis": {"oasis", true}, "new jeans": {"newjeans", true}, "bts": {"bts", true}, "방탄 소년단": {"bts", true}, "spring": {"", false},
	} {
		f, err := findSing(ctx, db, artists, q)
		require.NoError(t, err)
		assert.Equal(t, want.slug, f.Slug, q)
		assert.Equal(t, want.first, f.ArtistFirst, q)
	}
}

func TestCachedSingArtists(t *testing.T) {
	db, at := pkg.NewTestPG(t), time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	artists := cachedSingArtists(db, func() time.Time { return at })
	names := func() int {
		gone, cancel := context.WithCancel(t.Context())
		cancel() // 먼저 나간 손님 때문에 다음 손님까지 못 보면 안 된다
		a, err := artists(gone)
		require.NoError(t, err)
		return len(a.list)
	}
	addNamedSong(t, db, "a", "Coldplay", 1, 1)
	assert.Equal(t, 1, names())
	addNamedSong(t, db, "b", "Queen", 2, 1)
	assert.Equal(t, 1, names())
	at = at.Add(singArtistsTTL)
	assert.Equal(t, 1, names(), "새로 읽는 동안에는 기다리지 않고 옛 목록을 본다")
	require.Eventually(t, func() bool { return names() == 2 }, 5*time.Second, 10*time.Millisecond)
	_, err := db.Exec(`alter table song_info rename to broken`)
	require.NoError(t, err)
	at = at.Add(singArtistsTTL)
	assert.Equal(t, 2, names())
	assert.Equal(t, 2, names())
}

// 한글이 아닌 가수는 원래 이름으로 보이고, 영어 이름은 주소에만 쓴다.
func TestSingArtistsJapanese(t *testing.T) {
	db, ctx := pkg.NewTestPG(t), t.Context()
	marigold := addNamedSong(t, db, "マリーゴールド", "あいみょん", 1, 20)
	addNamedSong(t, db, "裸の心", "あいみょん", 2, 10)
	spring := addNamedSong(t, db, "봄날", "방탄소년단", 3, 5)
	addForeignName(t, db, 1, "", "", "Aimyon")
	addForeignName(t, db, 2, "", "", "Aimyon")
	addForeignName(t, db, 3, "", "", "BTS")
	_, err := db.Exec(`update song_info set country = 'JPN' where artist_name = 'あいみょん'`)
	require.NoError(t, err)

	artists, err := loadSingArtists(ctx, db)
	require.NoError(t, err)
	require.NotNil(t, artists.bySlug["aimyon"])
	assert.Equal(t, "あいみょん", artists.bySlug["aimyon"].Name)
	assert.False(t, artists.bySlug["aimyon"].KPop)
	songs, err := pickSing(ctx, db, artists, []int64{marigold, spring})
	require.NoError(t, err)
	assert.Equal(t, []string{"あいみょん", "aimyon", "BTS", "bts"}, []string{songs[0].Artist, songs[0].ArtistSlug, songs[1].Artist, songs[1].ArtistSlug})
}

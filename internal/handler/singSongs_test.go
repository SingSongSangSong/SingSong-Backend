package handler

import (
	"SingSong-Server/internal/pkg"
	"testing"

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
	add(3, "Dynamite(Holiday Remix)", "방탄소년단", 700, "BTS")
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
	assert.Equal(t, "BTS", bts.Name)
	assert.ElementsMatch(t, []string{"방탄소년단", "bts"}, bts.Keys)
	assert.True(t, bts.KPop)
	assert.False(t, artists.bySlug["coldplay"].KPop)
	assert.Equal(t, []string{"coldplay", "bts"}, []string{artists.list[0].Slug, artists.list[1].Slug}, "좋아요 합 순")
	assert.Len(t, artists.list, 2, "영어로 적을 수 없는 가수와 여럿이 부른 이름은 뺀다")

	numbers := func(songs []singSong, err error) (out []int) {
		require.NoError(t, err)
		for _, s := range songs {
			out = append(out, s.Number)
		}
		return out
	}
	assert.Equal(t, []int{1, 2, 8, 9, 7}, numbers(artistSing(ctx, db, artists, bts)))
	assert.Equal(t, []int{1, 2, 8, 9, 7, 11}, numbers(popularSing(ctx, db, artists, "KOR")), "나라가 빈 곡은 한글이 있거나 라틴 이름이어도 가요로 본다")
	assert.Equal(t, []int{10}, numbers(popularSing(ctx, db, artists, "ENG")))
	assert.Equal(t, []int{9, 1}, numbers(pickSing(ctx, db, artists, []int64{collab, gone, spring, 999})), "순서대로, 없는 곡은 뺀다")
	assert.Equal(t, []int{1}, numbers(findSing(ctx, db, artists, "봄날")))

	songs, err := pickSing(ctx, db, artists, []int64{spring, collab, pop})
	require.NoError(t, err)
	assert.Equal(t, singSong{ID: spring, Number: 1, Title: "r", Sub: "봄날", Artist: "BTS", ArtistSlug: "bts"}, songs[0])
	assert.Equal(t, []string{"coldplay", "Coldplay,방탄소년단"}, []string{songs[1].ArtistSlug, songs[1].Artist})
	assert.Equal(t, "coldplay", songs[2].ArtistSlug)
}

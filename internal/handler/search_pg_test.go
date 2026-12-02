package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seed(t *testing.T, db *sql.DB) {
	rows := [][]string{
		{"사랑했지만", "김광석", "ㅅㄹㅎㅈㅁ", "ㄱㄱㅅ"},
		{"사랑 안 해", "백지영", "ㅅㄹ ㅇ ㅎ", "ㅂㅈㅇ"},
		{"Good Day", "IU", "", ""},
		{"100%", "테스트", "", ""},
	}
	for i, r := range rows {
		_, err := db.Exec(`insert into song_info(song_name, artist_name, song_name_chosung, artist_name_chosung, song_number) values ($1,$2,$3,$4,$5)`, r[0], r[1], r[2], r[3], 1000+i)
		require.NoError(t, err)
	}
}

func TestSearchSongsByName(t *testing.T) {
	db := pkg.NewTestPG(t)
	seed(t, db)
	ctx := context.Background()
	names := func(kw string) []string {
		s, err := searchSongsByName(ctx, db, kw, 10, 0)
		require.NoError(t, err)
		out := []string{}
		for _, x := range s {
			out = append(out, x.SongName)
		}
		return out
	}
	assert.ElementsMatch(t, []string{"사랑했지만", "사랑 안 해"}, names("사랑")) // 순서는 similarity
	assert.Equal(t, []string{"사랑 안 해"}, names("사랑안해"))
	assert.Equal(t, []string{"사랑했지만"}, names("ㅅㄹㅎ"))
	assert.Equal(t, []string{"Good Day"}, names("good"))
	assert.Equal(t, []string{"100%"}, names("%"))
	assert.Equal(t, []string{}, names("'"))
	assert.Equal(t, []string{}, names("  "))
}

func TestSearchSongsByArtist(t *testing.T) {
	db := pkg.NewTestPG(t)
	seed(t, db)
	ctx := context.Background()
	names := func(kw string) []string {
		s, err := searchSongsByArtist(ctx, db, kw, 10, 0)
		require.NoError(t, err)
		out := []string{}
		for _, x := range s {
			out = append(out, x.SongName)
		}
		return out
	}
	assert.Equal(t, []string{"Good Day"}, names("iu"))
	assert.Equal(t, []string{"사랑했지만"}, names("ㄱㄱㅅ"))
	assert.Equal(t, []string{"사랑했지만"}, names("김광"))
}

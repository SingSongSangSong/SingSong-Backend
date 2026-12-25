package handler

import (
	"SingSong-Server/internal/db/models"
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

func addSearchSong(t *testing.T, db *sql.DB, name, artist string, number int, likes any, mr, live bool) {
	t.Helper()
	_, err := db.Exec(`insert into song_info (song_name, artist_name, song_number, melon_likes, is_mr, is_live) values ($1,$2,$3,$4,$5,$6)`, name, artist, number, likes, mr, live)
	require.NoError(t, err)
}

func searchNumbers(t *testing.T, songs models.SongInfoSlice, err error) []int {
	t.Helper()
	require.NoError(t, err)
	out := []int{}
	for _, s := range songs {
		out = append(out, s.SongNumber)
	}
	return out
}

// 가수로 찾으면 그 가수의 인기곡이 먼저 나온다. MR·라이브는 번호가 다른 곡이라 빼지 않고 원곡 뒤에 둔다.
func TestSearchSongsByArtistPopularFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	ctx := context.Background()
	addSearchSong(t, db, "좋아요 모름", "EXO", 1, nil, false, false)
	addSearchSong(t, db, "덜 유명", "EXO", 2, 10, false, false)
	addSearchSong(t, db, "대표곡", "EXO", 3, 900, true, false)
	addSearchSong(t, db, "대표곡", "EXO", 4, 900, false, true)
	addSearchSong(t, db, "대표곡", "EXO", 5, 900, false, false)
	addSearchSong(t, db, "같이 부른 곡", "EXO(Feat.누구)", 6, 500, false, false)
	addSearchSong(t, db, "다른 그룹", "EXO-K", 7, 5000, false, false)
	addSearchSong(t, db, "멤버 솔로", "백현(EXO)", 8, 9000, false, false)
	addSearchSong(t, db, "둘이 부른 곡", "다이나믹듀오, exo", 9, 20, false, false)

	want := []int{5, 6, 2, 1, 3, 4, 7, 9, 8}
	songs, err := searchSongsByArtist(ctx, db, "exo", 20, 0)
	assert.Equal(t, want, searchNumbers(t, songs, err))

	paged := []int{}
	for offset := 0; offset < len(want); offset += 4 {
		songs, err := searchSongsByArtist(ctx, db, "exo", 4, offset)
		paged = append(paged, searchNumbers(t, songs, err)...)
	}
	assert.Equal(t, want, paged, "쪽을 넘겨도 빠지거나 겹치지 않는다")
}

// 제목이 똑같이 맞는 곡끼리는 인기곡이 먼저다. 제목이 덜 맞는 곡은 인기가 많아도 뒤에 둔다.
func TestSearchSongsByNameSameTitlePopularFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSearchSong(t, db, "가시", "모르는 가수", 1, 5, false, false)
	addSearchSong(t, db, "가시", "버즈", 2, 900, true, false)
	addSearchSong(t, db, "가시", "버즈", 3, 900, false, false)
	addSearchSong(t, db, "가시나무", "다른 가수", 4, 9000, false, false)
	songs, err := searchSongsByName(context.Background(), db, "가시", 10, 0)
	assert.Equal(t, []int{3, 1, 2, 4}, searchNumbers(t, songs, err))
}

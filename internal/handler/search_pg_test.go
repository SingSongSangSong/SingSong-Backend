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

// 한글로 찾으면 영어 이름으로 등록된 곡이, 영어로 찾으면 한글 이름으로 등록된 곡이 나온다.
func TestSearchSongsByArtistOtherLanguageName(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSearchSong(t, db, "다른 가수가 부른 곡", "비투비포유(BTOB 4U)", 1, 9000, false, false)
	addSearchSong(t, db, "덜 유명", "BTOB", 2, 10, false, false)
	addSearchSong(t, db, "대표곡", "BTOB(서은광,이창섭)", 3, 900, false, false)
	addSearchSong(t, db, "멤버 솔로", "서은광(BTOB)", 4, 5000, false, false)
	addSearchSong(t, db, "봄날", "방탄소년단", 5, 900, false, false)
	addSearchSong(t, db, "영어로 적힌 곡", "RM(BTS)", 6, 9000, false, false)
	addSearchSong(t, db, "스키즈 곡", "스트레이 키즈", 7, 10, false, false)
	addSearchSong(t, db, "상관없는 곡", "아무개", 8, 99999, false, false)
	for _, tc := range []struct {
		kw   string
		want []int
	}{
		{"비투비", []int{3, 2, 1, 4}},
		{"btob", []int{3, 2, 1, 4}},
		{"BTS", []int{5, 6}},
		{"stray kids", []int{7}},
		{"없는가수", []int{}},
	} {
		songs, err := searchSongsByArtist(context.Background(), db, tc.kw, 20, 0)
		assert.Equal(t, tc.want, searchNumbers(t, songs, err), tc.kw)
	}
	songs, err := searchSongsByName(context.Background(), db, "BTS", 20, 0)
	assert.Empty(t, searchNumbers(t, songs, err), "제목 검색에는 가수 이름표를 쓰지 않는다")
}

func addForeignName(t *testing.T, db *sql.DB, number int, en, roman, artistEn string) {
	t.Helper()
	_, err := db.Exec(`insert into song_foreign_name (song_info_id, name_en, name_roman, artist_en)
		select song_info_id, $2, $3, $4 from song_info where song_number = $1`, number, en, roman, artistEn)
	require.NoError(t, err)
}

// 한글을 모르는 사람: 영어 제목, 로마자 발음, 가수의 영어 이름으로 찾는다. 한글 검색은 달라지지 않는다.
func TestSearchSongsForeignName(t *testing.T) {
	db := pkg.NewTestPG(t)
	ctx := context.Background()
	addSearchSong(t, db, "봄날", "방탄소년단", 1, 500, false, false)
	addSearchSong(t, db, "좋은 날", "IU", 2, 100, false, false)
	addSearchSong(t, db, "Good Day For You", "이름표 없는 가수", 3, 900, false, false)
	addSearchSong(t, db, "나비", "나비 가수", 4, 10, false, false)
	addSearchSong(t, db, "하나", "하나 가수", 5, 9000, false, false)
	addSearchSong(t, db, "봄날은 간다", "새 이름 그룹", 6, 50, false, false)
	addSearchSong(t, db, "봄날", "방탄소년단", 7, 900, true, false)

	byName := func(kw string) []int {
		songs, err := searchSongsByName(ctx, db, kw, 20, 0)
		return searchNumbers(t, songs, err)
	}
	byArtist := func(kw string) []int {
		songs, err := searchSongsByArtist(ctx, db, kw, 20, 0)
		return searchNumbers(t, songs, err)
	}
	korean := []string{"봄", "봄날", "봄 날", "나", "방탄"}
	before := map[string][2][]int{}
	for _, kw := range korean {
		before[kw] = [2][]int{byName(kw), byArtist(kw)}
	}

	addForeignName(t, db, 1, "Spring Day", "bomnal", "BTS")
	addForeignName(t, db, 2, "Good Day", "joeun nal", "")
	addForeignName(t, db, 4, "", "nabi", "")
	addForeignName(t, db, 5, "", "hana", "")
	addForeignName(t, db, 6, "", "bomnareun ganda", "New Name Group")
	addForeignName(t, db, 7, "Spring Day", "bomnal", "BTS")

	for kw, want := range map[string][]int{
		"spring day": {1, 7}, "SpringDay": {1, 7}, "bom nal": {1, 7}, "BOMNAL": {1, 7},
		"Good Day": {2, 3},    // 완전히 같은 영어 제목이 더 인기 있는 부분 일치보다 먼저
		"bomna":    {1, 6, 7}, // 앞부분이 같은 곡끼리는 원곡, 좋아요 순
		"na":       {4},       // 짧은 말은 발음 중간에서 찾지 않는다
		"omna":     {1, 6, 7},
		"%":        {}, "_": {}, "'": {}, " ": {},
	} {
		assert.Equal(t, want, byName(kw), kw)
	}
	assert.Equal(t, []int{6}, byArtist("new name group"))
	assert.Equal(t, []int{1, 7}, byArtist("bts"))
	for _, kw := range korean {
		assert.Equal(t, before[kw], [2][]int{byName(kw), byArtist(kw)}, kw)
	}
}

// 짧은 영어로 찾을 때 발음만 우연히 같은 한국 곡이 영어 제목인 곡을 밀어내지 않는다.
func TestSearchSongsLatinTitleBeforeRoman(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSearchSong(t, db, "방에 혼자", "가", 1, 9000, false, false)
	addSearchSong(t, db, "Bang Bang", "나", 2, nil, false, false)
	addSearchSong(t, db, "뱅뱅뱅", "다", 3, 10, false, false)
	addForeignName(t, db, 1, "", "bange honja", "")
	addForeignName(t, db, 3, "Bang Bang Bang", "baengbaengbaeng", "")
	songs, err := searchSongsByName(context.Background(), db, "bang", 20, 0)
	assert.Equal(t, []int{3, 2, 1}, searchNumbers(t, songs, err))
}

// 제목의 문장부호는 있으나 없으나 완전히 같은 제목으로 친다. 부호뿐인 검색어는 부호 그대로 견준다.
func TestSearchSongsLatinPunctuation(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSearchSong(t, db, "Melody", "가", 1, 9000, false, false)
	addSearchSong(t, db, "ME!", "나", 2, nil, false, false)
	addSearchSong(t, db, "%%", "다", 3, 9000, false, false)
	addSearchSong(t, db, "%", "라", 4, nil, false, false)
	addSearchSong(t, db, "너와 나", "마", 5, 9000, false, false)
	addSearchSong(t, db, "나", "바", 6, nil, false, false)
	addForeignName(t, db, 5, "Don't You", "neowa na", "")
	addForeignName(t, db, 6, "Dont You...", "na", "")
	for kw, want := range map[string][]int{"me": {2, 1}, "ME!": {2}, "%": {4, 3}, "don't you": {5}} {
		songs, err := searchSongsByName(context.Background(), db, kw, 20, 0)
		assert.Equal(t, want, searchNumbers(t, songs, err), kw)
	}
}

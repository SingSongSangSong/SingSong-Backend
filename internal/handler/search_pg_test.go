package handler

import (
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"os"
	"strings"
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

// 외국인은 "dynamite bts"처럼 제목과 가수를 함께 쓴다. 제목만으로 나오는 검색은 달라지지 않는다.
func TestSearchSongsTitleAndArtist(t *testing.T) {
	db := pkg.NewTestPG(t)
	ctx := context.Background()
	addSearchSong(t, db, "Dynamite(Holiday Remix)", "방탄소년단", 1, 500, false, false)
	addSearchSong(t, db, "Dynamite", "방탄소년단", 2, 500, false, false)
	addSearchSong(t, db, "Dynamite", "방탄소년단", 3, 500, true, false)
	addSearchSong(t, db, "Dynamite", "Taio Cruz", 4, 9000, false, false)
	addSearchSong(t, db, "봄날", "방탄소년단", 5, 900, false, false)
	addSearchSong(t, db, "TOMBOY", "(여자)아이들", 6, 10, false, false)
	addSearchSong(t, db, "특", "스트레이 키즈", 7, 10, false, false)
	addSearchSong(t, db, "Kids", "Stray", 8, 10, false, false)
	addSearchSong(t, db, "APT.", "로제(ROSE),Bruno Mars", 9, 10, false, false)
	addSearchSong(t, db, "뱅뱅뱅 (Bang Bang Bang)", "빅뱅", 10, 10, false, false)
	addSearchSong(t, db, "봄여름가을겨울 (Still Life)", "빅뱅", 11, 900, false, false)
	addForeignName(t, db, 10, "", "", "BIGBANG")
	addForeignName(t, db, 11, "Still Life", "", "BIGBANG")
	for _, n := range []int{1, 2, 3, 5} {
		addForeignName(t, db, n, map[int]string{5: "Spring Day"}[n], "", "BTS")
	}
	addForeignName(t, db, 6, "", "", "i-dle")
	addForeignName(t, db, 7, "S-Class", "teuk", "Stray Kids")

	byName := func(kw string, limit, offset int) []int {
		songs, err := searchSongsByName(ctx, db, kw, limit, offset)
		return searchNumbers(t, songs, err)
	}
	for kw, want := range map[string][]int{
		"dynamite bts": {2, 1, 3}, "BTS Dynamite": {2, 1, 3}, "dynamite - bts": {2, 1, 3}, "Dynamite by BTS": {2, 1, 3},
		"spring day bts": {5}, "봄날 방탄소년단": {5}, "tomboy idle": {6}, "rose apt": {9}, "bang bang bang bigbang": {10}, "s-class stray kids": {7},
		"dynamite":    {4, 2, 1, 3}, // 제목만으로 나오면 그대로
		"stray kids":  {8},          // 가수 이름뿐이면 그 가수의 곡을 제목 결과에 섞지 않는다
		"dynamite iu": {}, "% _": {}, "- -": {},
	} {
		assert.ElementsMatch(t, want, byName(kw, 20, 0), kw)
	}
	assert.Equal(t, []int{2, 1, 3}, byName("dynamite bts", 20, 0), "원곡, 짧은 제목, 반주 순")
	assert.Equal(t, []int{1}, byName("dynamite bts", 1, 1), "다음 쪽도 이어진다")
	assert.Empty(t, byName("spring day", 20, 20), "제목만으로 나온 검색의 끝에 다른 곡을 붙이지 않는다")
}

// "PSY"로 찾으면 Psycho보다 싸이의 곡이 먼저다. 이름이 같은 가수가 있어도 똑같은 제목이 있으면 제목이 먼저다.
func TestWebSongRowsSameArtistFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSearchSong(t, db, "Psycho", "레드벨벳", 1, 9000, false, false)
	addSearchSong(t, db, "강남스타일", "싸이", 2, 100, false, false)
	addForeignName(t, db, 2, "Gangnam Style", "gangnamseutail", "PSY")
	addSearchSong(t, db, "어땠을까", "싸이,IU", 5, 200, false, false) // 함께 부른 곡에는 가수의 영어 이름이 없다
	addSearchSong(t, db, "Golden", "HUNTR/X", 3, 9000, false, false)
	addSearchSong(t, db, "나의 노래", "Golden", 4, 10, false, false)
	for kw, want := range map[string][]int{"psy": {5, 2, 1}, "golden": {3, 4}} {
		songs, err := webSongRows(context.Background(), db, kw, 20)
		require.NoError(t, err)
		got := []int{}
		for _, s := range songs {
			got = append(got, s.SongNumber)
		}
		assert.Equal(t, want, got, kw)
	}
}

// 여행객은 번체, 악센트, 뒤집힌 이름으로 찾는다. 원래 글자로 맞은 곡이 먼저다.
func TestSearchSongsFolded(t *testing.T) {
	db := pkg.NewTestPG(t)
	ctx := context.Background()
	addSearchSong(t, db, "光年之外", "G.E.M.邓紫棋", 1, nil, false, false)
	addSearchSong(t, db, "小幸运", "田馥甄", 2, nil, false, false)
	addSearchSong(t, db, "愛", "米津玄師", 3, nil, false, false)
	addSearchSong(t, db, "爱", "莫文蔚", 4, 9000, false, false)
	addSearchSong(t, db, "APT.", "로제(ROSE),Bruno Mars", 5, 10, false, false)
	addSearchSong(t, db, "First Love", "宇多田ヒカル", 6, 900, false, false)
	addSearchSong(t, db, "Automatic", "宇多田ヒカル", 7, 100, false, false)
	addForeignName(t, db, 6, "", "", "Hikaru Utada")
	addForeignName(t, db, 7, "", "", "Hikaru Utada")
	addSearchSong(t, db, "사랑은 늘 도망가", "임영웅", 8, 100, false, false)
	addForeignName(t, db, 8, "", "", "Lim Young Woong") // 낱말의 가운데에 my와 you가 들어 있다
	addSearchSong(t, db, "다시 사랑한다면", "김필", 9, 100, false, false)
	addForeignName(t, db, 9, "", "", "Kim Feel")

	byName := func(kw string, limit, offset int) []int {
		songs, err := searchSongsByName(ctx, db, kw, limit, offset)
		return searchNumbers(t, songs, err)
	}
	byArtist := func(kw string, limit, offset int) []int {
		songs, err := searchSongsByArtist(ctx, db, kw, limit, offset)
		return searchNumbers(t, songs, err)
	}
	for kw, want := range map[string][]int{"小幸運": {2}, "愛": {3, 4}, "爱": {4}, "first love utada hikaru": {6}, "小幸運 田馥甄": {2}, "光年之外 鄧紫棋": {1}} {
		assert.Equal(t, want, byName(kw, 20, 0), kw)
	}
	assert.Equal(t, []int{3}, byName("愛", 1, 0))
	assert.Equal(t, []int{4}, byName("愛", 1, 1))
	for kw, want := range map[string][]int{"鄧紫棋": {1}, "ROSÉ": {5}, "Hikaru Utada": {6, 7}, "Utada Hikaru": {6, 7}, "utada": {6, 7}, "Utada Nobody": {},
		"my you": {}, "i feel": {}, "Woong Lim Young": {8}, "Mars ROSÉ": {5}, strings.Repeat("Utada Hikaru ", 5): {}} {
		assert.Equal(t, want, byArtist(kw, 20, 0), kw)
	}
	assert.Equal(t, []int{7}, byArtist("Utada Hikaru", 1, 1))
	assert.Empty(t, byArtist("Hikaru Utada", 20, 20))
}

// 화면에 숨긴 영어 이름으로 찾아도, 같은 말이 든 제목보다 그 가수의 곡이 먼저 나온다.
func TestWebSongRowsHiddenName(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSearchSong(t, db, "Aimyon Story", "다른 가수", 1, 9000, false, false)
	addSearchSong(t, db, "マリーゴールド", "あいみょん", 2, 10, false, false)
	addForeignName(t, db, 2, "", "", "Aimyon")
	songs, err := webSongRows(context.Background(), db, "Aimyon", 10)
	require.NoError(t, err)
	require.Len(t, songs, 2)
	assert.Equal(t, 2, songs[0].SongNumber)
}

// 가수 이름과 똑같은 제목이 있으면 그 제목만 앞에 오고, 말이 들어 있기만 한 제목은 가수의 곡 뒤로 간다.
// 악센트를 떼어야 맞는 제목은 똑같은 제목이 아니다.
func TestWebSongRowsExactTitleThenArtist(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSearchSong(t, db, "Mayday", "빅톤", 1, 9000, false, false)
	addSearchSong(t, db, "Mayday Parade", "다른 가수", 2, 8000, false, false)
	addSearchSong(t, db, "突然好想你", "五月天", 3, 10, false, false)
	addForeignName(t, db, 3, "", "", "Mayday")
	addSearchSong(t, db, "Rose", "이하이", 4, 9000, false, false)
	addSearchSong(t, db, "BLACK SHOUT", "Roselia", 5, 8000, false, false)
	addSearchSong(t, db, "Gone", "로제(ROSE)", 6, 100, false, false)
	addForeignName(t, db, 6, "", "", "ROSÉ")
	addSearchSong(t, db, "APT.", "로제(ROSE),Bruno Mars", 7, 9000, false, false)
	addForeignName(t, db, 7, "", "", "ROSÉ, Bruno Mars")
	for kw, want := range map[string][]int{"Mayday": {1, 3, 2}, "ROSÉ": {6, 7, 5, 4}} {
		songs, err := webSongRows(context.Background(), db, kw, 20)
		require.NoError(t, err)
		got := []int{}
		for _, s := range songs {
			got = append(got, s.SongNumber)
		}
		assert.Equal(t, want, got, kw)
	}
}

// 일본 노래를 한국에서 부르는 제목으로 찾는다. 한국 노래의 순서는 그대로이고, 일본 노래는 그 뒤에 붙는다.
func TestSearchSongsKoreanTitle(t *testing.T) {
	db := pkg.NewTestPG(t)
	ctx := context.Background()
	addSearchSong(t, db, "晩餐歌", "tuki.", 52788, 9000, false, false)
	addSearchSong(t, db, "ヒロイン", "back number", 27762, 9000, false, false)
	addSearchSong(t, db, "ベテルギウス(ドラマ'SUPER RICH' OST)", "優里", 68553, 9000, false, false)
	addSearchSong(t, db, "怪獣の花唄", "Vaundy", 52988, 9000, false, false)
	addSearchSong(t, db, "サムライハート (Some Like it Hot)(銀魂 ED)", "SPYAIR", 27527, 9000, false, false)
	addSearchSong(t, db, "残酷な天使のテーゼ(新世紀エヴァンゲリオン OP)", "高橋洋子", 25246, 9000, false, false)
	addSearchSong(t, db, "抜錨", "ナナホシ管弦楽団(Feat.巡音ルカ)", 90279, 9000, false, false)
	addSearchSong(t, db, "번호만 같은 곡", "아무개", 68807, 9000, false, false) // 踊り子의 번호
	addSearchSong(t, db, "만찬가", "태연", 70427, 10, false, false)
	addSearchSong(t, db, "내 영혼의 히로인", "남진", 1939, nil, false, false)
	addSearchSong(t, db, "히로인", "아무개", 1, 5, true, false)

	byName := func(kw string, limit, offset int) []int {
		songs, err := searchSongsByName(ctx, db, kw, limit, offset)
		return searchNumbers(t, songs, err)
	}
	assert.Equal(t, []int{1, 1939}, byName("히로인", 20, 0))

	_, err := db.Exec(`update song_info set song_name_chosung = null where song_number in (27762, 52788)`) // 초성이 null이어도 앞으로 오지 않는다
	require.NoError(t, err)
	fill, err := os.ReadFile("../../docs/sql/2027-01-02-korean-titles.sql")
	require.NoError(t, err)
	for range 2 { // 여러 번 돌려도 된다
		_, err = db.Exec(string(fill))
		require.NoError(t, err)
	}

	for kw, want := range map[string][]int{
		"만찬가": {70427, 52788}, "히로인": {1, 1939, 27762}, "베텔기우스": {68553}, "괴수의 꽃노래": {52988}, "괴수의꽃": {52988},
		"사무라이 하트": {27527}, "잔혹한 천사의 테제": {25246}, "발묘": {90279},
		"만찬가 tuki": {52788}, "무희": {}, "ㅎㄹㅇ": {}, "%": {}, ",": {},
	} {
		assert.Equal(t, want, byName(kw, 20, 0), kw)
	}
	assert.Equal(t, []int{27762}, byName("히로인", 2, 2), "다음 쪽도 이어진다")
	near, _, err := searchNear(ctx, db, "괴수의 꽃노레", 10)
	assert.Equal(t, []int{52988}, searchNumbers(t, near, err))

	addSearchSong(t, db, "Pretender", "Official髭男dism", 68058, 10, false, false)
	songs, err := searchSongsByArtist(ctx, db, "히게단", 20, 0)
	assert.Equal(t, []int{68058}, searchNumbers(t, songs, err))
}

// 일본 가수를 한글 이름으로 찾는다. 가수는 운영에 적힌 이름 그대로다.
func TestSearchSongsByJapaneseArtistInHangul(t *testing.T) {
	db := pkg.NewTestPG(t)
	typed := map[string]string{"백넘버": "back number", "백 넘버": "back number", "요루시카": "ヨルシカ", "츠키": "tuki.", "시이나 링고": "椎名林檎", "호시노 겐": "星野源",
		"나토리": "なとり", "크리피넛츠": "CreepyNuts", "크리피 너츠": "CreepyNuts", "우타다 히카루": "宇多田ヒカル"}
	number := map[string]int{}
	for _, artist := range typed {
		if number[artist] == 0 {
			number[artist] = len(number) + 1
			addSearchSong(t, db, "노래", artist, number[artist], 10, false, false)
		}
	}
	addSearchSong(t, db, "다른 표기", "Creepy Nuts", 100, 1, false, false)
	for kw, artist := range typed {
		want := []int{number[artist]}
		if artist == "CreepyNuts" {
			want = append(want, 100)
		}
		songs, err := searchSongsByArtist(context.Background(), db, kw, 20, 0)
		assert.Equal(t, want, searchNumbers(t, songs, err), kw)
	}
}

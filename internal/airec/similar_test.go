package airec

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSimilarToSetNearSeeds(t *testing.T) {
	db := pkg.NewTestPG(t)
	s1 := addSong(t, db, tsong{name: "씨앗1", artist: "씨앗가수1", tj: 1})
	s2 := addSong(t, db, tsong{name: "씨앗2", artist: "씨앗가수2", tj: 1})
	addEmb(t, db, s1, axisVec(1, 2, 0))
	addEmb(t, db, s2, axisVec(1, 2, 1))
	for i, w := range []float32{0.3, 0.5, 0.7} {
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("가까운%d", i), artist: fmt.Sprintf("가까운가수%d", i), tj: 1}), axisVec(1, 2, w))
	}
	for i := 1; i <= 20; i++ {
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("먼%d", i), artist: fmt.Sprintf("먼가수%d", i), tj: float64(i)}), axisVec(9, 10, 0))
	}
	got, err := SimilarToSet(context.Background(), deps(db, nil), User{}, []int64{s1, s2}, nil, 10)
	require.NoError(t, err)
	require.Len(t, got, 10)
	var first []string
	for _, s := range got[:3] {
		first = append(first, s.Title)
	}
	assert.ElementsMatch(t, []string{"가까운0", "가까운1", "가까운2"}, first)
	for _, s := range got {
		assert.NotContains(t, []int64{s1, s2}, s.SongInfoID)
	}
}

func TestSimilarToSetExcludes(t *testing.T) {
	db := pkg.NewTestPG(t)
	s1 := addSong(t, db, tsong{name: "씨앗1", artist: "씨앗가수1", tj: 1})
	s2 := addSong(t, db, tsong{name: "씨앗2", artist: "씨앗가수2", tj: 1})
	addEmb(t, db, s1, axisVec(1, 2, 0))
	addEmb(t, db, s2, axisVec(1, 2, 1))
	ex := addSong(t, db, tsong{name: "제외곡", artist: "제외가수", tj: 1})
	addEmb(t, db, ex, axisVec(1, 2, 0.5))
	dup := addSong(t, db, tsong{name: "씨앗1 (MR)", artist: "씨앗가수1", tj: 1}) // other number of the same song
	addEmb(t, db, dup, axisVec(1, 2, 0.4))
	for i := 1; i <= 20; i++ {
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), tj: float64(i)}), axisVec(1, 2, 0.6))
	}
	got, err := SimilarToSet(context.Background(), deps(db, nil), User{}, []int64{s1, s2}, []int64{ex}, 10)
	require.NoError(t, err)
	require.Len(t, got, 10)
	for _, s := range got {
		assert.NotContains(t, []int64{s1, s2, ex, dup}, s.SongInfoID, s.Title)
	}
}

func TestSimilarToSetNoEmbeddingsFallsBack(t *testing.T) {
	db := pkg.NewTestPG(t)
	s1 := addSong(t, db, tsong{name: "씨앗1", artist: "씨앗가수1", genre: "발라드", tj: 1})
	s2 := addSong(t, db, tsong{name: "씨앗2", artist: "씨앗가수2", genre: "발라드, 국내드라마", tj: 1})
	addMany(t, db, 25, "발라드", "")
	addMany(t, db, 25, "댄스", "")
	mustExec(t, db, `update song_info set tj_score = tj_score + 100 where genre = '댄스'`) // popularity alone would pick dance
	got, err := SimilarToSet(context.Background(), deps(db, nil), User{}, []int64{s1, s2}, nil, 10)
	require.NoError(t, err)
	require.Len(t, got, 10)
	for _, s := range got {
		assert.Equal(t, "발라드", s.Genre, s.Title)
	}
}

func TestSimilarToSetNoSeedsPopular(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 30, "발라드", "")
	got, err := SimilarToSet(context.Background(), deps(db, nil), User{}, nil, nil, 10)
	require.NoError(t, err)
	require.Len(t, got, 10)
	assert.Equal(t, "발라드곡30", got[0].Title)
}

func TestSimilarToSetFillsWhenNeighboursOneArtist(t *testing.T) {
	db := pkg.NewTestPG(t)
	s := addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", tj: 1})
	addEmb(t, db, s, axisVec(1, 2, 0))
	for i := 0; i < 12; i++ {
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("이웃%d", i), artist: "한가수", tj: 1}), axisVec(1, 2, 0.1))
	}
	addMany(t, db, 40, "댄스", "")
	got, err := SimilarToSet(context.Background(), deps(db, nil), User{}, []int64{s}, nil, 10)
	require.NoError(t, err)
	assert.Len(t, got, 10)
}

func TestSimilarToSetFillsWhenNeighboursAreTwins(t *testing.T) {
	db := pkg.NewTestPG(t)
	s := addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", tj: 1})
	addEmb(t, db, s, axisVec(1, 2, 0))
	for i := 0; i < 12; i++ {
		addEmb(t, db, addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", tj: 1}), axisVec(1, 2, 0.1))
	}
	addMany(t, db, 40, "댄스", "")
	got, err := SimilarToSet(context.Background(), deps(db, nil), User{}, []int64{s}, nil, 10)
	require.NoError(t, err)
	assert.Len(t, got, 10)
	for _, g := range got {
		assert.NotEqual(t, DedupeKey("씨앗", "씨앗가수"), DedupeKey(g.Title, g.Artist))
	}
}

func TestSimilarToSetPrefersKnownFill(t *testing.T) {
	db := pkg.NewTestPG(t)
	s1 := addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", tj: 1, genre: "발라드", likes: 50000})
	addEmb(t, db, s1, axisVec(1, 2, 0))
	for i := 0; i < 15; i++ { // embedded neighbours, all under the threshold
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("이웃%d", i), artist: fmt.Sprintf("이웃가수%d", i), tj: 1, genre: "발라드"}), axisVec(1, 2, 0.1))
	}
	for i := 0; i < 15; i++ { // known songs of the seed's genre, no embedding
		addSong(t, db, tsong{name: fmt.Sprintf("아는곡%d", i), artist: fmt.Sprintf("아는가수%d", i), tj: 1, genre: "발라드", likes: 20000})
	}
	got, err := SimilarToSet(context.Background(), deps(db, nil), User{}, []int64{s1}, nil, 10)
	require.NoError(t, err)
	require.Len(t, got, 10)
	for _, s := range got {
		assert.True(t, Known(s.Candidate), s.Title)
	}
}

func TestSimilarToSetKeepsGenreWhenFewKnown(t *testing.T) {
	db := pkg.NewTestPG(t)
	s1 := addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", tj: 1, genre: "J-POP", likes: 50000})
	addEmb(t, db, s1, axisVec(1, 2, 0))
	for i := 0; i < 15; i++ { // lesser-known J-POP neighbours
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("제이팝%d", i), artist: fmt.Sprintf("제이가수%d", i), tj: 1, genre: "J-POP"}), axisVec(1, 2, 0.1))
	}
	for i := 0; i < 3; i++ { // only 3 known J-POP songs
		addSong(t, db, tsong{name: fmt.Sprintf("아는제이팝%d", i), artist: fmt.Sprintf("아는제이가수%d", i), tj: 1, genre: "J-POP", likes: 20000})
	}
	for i := 0; i < 30; i++ { // plenty of known songs of another genre
		addSong(t, db, tsong{name: fmt.Sprintf("발라드%d", i), artist: fmt.Sprintf("발라드가수%d", i), tj: 50, genre: "발라드", likes: 90000})
	}
	got, err := SimilarToSet(context.Background(), deps(db, nil), User{}, []int64{s1}, nil, 10)
	require.NoError(t, err)
	require.Len(t, got, 10)
	for _, s := range got {
		assert.Equal(t, "J-POP", s.Genre, s.Title)
	}
}

func titles(t *testing.T, db *sql.DB, ids []int64) []string {
	t.Helper()
	out := make([]string, len(ids))
	for i, id := range ids {
		require.NoError(t, db.QueryRow(`select song_name from song_info where song_info_id = $1`, id).Scan(&out[i]))
	}
	return out
}

func TestSimilarToSongNearestFirstThenMore(t *testing.T) {
	db := pkg.NewTestPG(t)
	s := addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", genre: "발라드", likes: 50000})
	addEmb(t, db, s, axisVec(1, 2, 0))
	for i := 0; i < 12; i++ { // nearest, but of another genre: picking 100 at once would push them behind the ballads
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("이웃%d", i), artist: fmt.Sprintf("이웃가수%d", i), genre: "댄스", likes: 20000}), axisVec(1, 2, 0.1))
	}
	for i := 0; i < 120; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("발라드%d", i), artist: fmt.Sprintf("발라드가수%d", i), genre: "발라드", likes: 20000})
	}
	got, err := SimilarToSong(context.Background(), deps(db, nil), s)
	require.NoError(t, err)
	require.Len(t, got, 100)
	for _, n := range titles(t, db, got[:10]) {
		assert.Contains(t, n, "이웃")
	}
	assert.Len(t, slices.Compact(slices.Sorted(slices.Values(got))), 100, "no song twice")
	assert.NotContains(t, got, s)
}

func TestSimilarToSongWithoutEmbeddingStartsWithArtist(t *testing.T) {
	db := pkg.NewTestPG(t)
	s := addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", genre: "댄스", likes: 10})
	addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", genre: "댄스", likes: 99999}) // another number of the same song
	addSong(t, db, tsong{name: "대표곡 (MR)", artist: "씨앗가수", likes: 99999, mr: true})
	var artist []int64
	for i, likes := range []int{40000, 30000, 20000, 11000} {
		artist = append(artist, addSong(t, db, tsong{name: fmt.Sprintf("대표곡%d", i), artist: "씨앗가수", genre: "댄스", likes: likes}))
	}
	addEmb(t, db, artist[0], axisVec(1, 2, 0))
	for i := 0; i < 12; i++ { // sounds like the artist's embedded song
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("이웃%d", i), artist: fmt.Sprintf("이웃가수%d", i), likes: 20000}), axisVec(1, 2, 0.1))
	}
	got, err := SimilarToSong(context.Background(), deps(db, nil), s)
	require.NoError(t, err)
	require.Greater(t, len(got), 10)
	assert.Equal(t, artist[:3], got[:3])
	for _, n := range titles(t, db, got[3:10]) {
		assert.Contains(t, n, "이웃")
	}
}

func TestSimilarToSongNothingToGoBy(t *testing.T) {
	db := pkg.NewTestPG(t)
	s := addSong(t, db, tsong{name: "네잎클로버", artist: "동요"}) // no genre, no embedding, and neither has the artist
	addSong(t, db, tsong{name: "곰 세 마리", artist: "동요"})
	addMany(t, db, 20, "댄스", "") // popular but unrelated
	for _, id := range []int64{s, 999999} {
		got, err := SimilarToSong(context.Background(), deps(db, nil), id)
		require.NoError(t, err)
		assert.Empty(t, got)
	}
}

func TestSimilarToSongIsCached(t *testing.T) {
	db := pkg.NewTestPG(t)
	d := deps(db, nil)
	d.RDB = pkg.NewTestRedis(t)
	s := addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", genre: "발라드"})
	addMany(t, db, 30, "발라드", "")
	first, err := SimilarToSong(context.Background(), d, s)
	require.NoError(t, err)
	require.NotEmpty(t, first)
	mustExec(t, db, `update song_info set tj_score = 100 - tj_score`) // pages must not reshuffle while someone scrolls
	again, err := SimilarToSong(context.Background(), d, s)
	require.NoError(t, err)
	assert.Equal(t, first, again)
}

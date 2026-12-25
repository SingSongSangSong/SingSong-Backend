package airec

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var songSeq atomic.Int32

type tsong struct {
	name, artist, genre, gender string
	tj                          float64
	likes                       int // melon_likes; 0 leaves it NULL
	mr, live, high              bool
	tags                        []string // Tags column names set to true
	country                     string   // KOR/ENG/JPN; "" leaves it NULL
}

func addSong(t *testing.T, db *sql.DB, s tsong) int64 {
	t.Helper()
	var id int64
	err := db.QueryRow(`insert into song_info (song_name, artist_name, genre, artist_gender, tj_score, is_mr, is_live, high, song_number, melon_likes, country)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,nullif($10,0),nullif($11,'')) returning song_info_id`,
		s.name, s.artist, s.genre, s.gender, s.tj, s.mr, s.live, s.high, 1000+int(songSeq.Add(1)), s.likes, s.country).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range s.tags {
		if !slices.Contains(Tags, tag) {
			t.Fatalf("unknown tag %q", tag)
		}
		mustExec(t, db, `update song_info set `+tag+` = true where song_info_id = $1`, id)
	}
	return id
}

// addMany inserts n ballad songs by distinct artists with tj_score 1..n.
func addMany(t *testing.T, db *sql.DB, n int, genre, gender string) {
	for i := 1; i <= n; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("%s곡%d", genre, i), artist: fmt.Sprintf("%s가수%d", genre, i), genre: genre, gender: gender, tj: float64(i)})
	}
}

// axisVec is a unit vector along axis a, tilted toward axis b by weight w (0 = pure axis a).
func axisVec(a, b int, w float32) []float32 {
	v := make([]float32, embedDim)
	v[a], v[b] = 1-w, w
	var n float32
	for _, x := range v {
		n += x * x
	}
	n = float32(math.Sqrt(float64(n)))
	for i := range v {
		v[i] /= n
	}
	return v
}

func addEmb(t *testing.T, db *sql.DB, id int64, v []float32) {
	t.Helper()
	if _, err := db.Exec(`insert into song_embedding (song_info_id, embedding, text_hash) values ($1,$2::vector,'x')`, id, VectorLiteral(v)); err != nil {
		t.Fatal(err)
	}
}

// fakeGemini answers generateContent with queryJSON and embeds every text as axis 5; delay applies to every request.
func fakeGemini(queryJSON string, delay time.Duration) (*Gemini, func()) {
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		if strings.Contains(r.URL.Path, "embedContent") {
			json.NewEncoder(w).Encode(map[string]any{"embedding": map[string]any{"values": axisVec(5, 6, 0)}})
			return
		}
		geminiReply(w, queryJSON)
	})
	return g, srv.Close
}

func deps(db *sql.DB, g *Gemini) Deps {
	return Deps{DB: db, RDB: nil, Gemini: g, Now: time.Now,
		Vocab: func(ctx context.Context) (Vocab, error) { return LoadVocab(ctx, db) }}
}

func TestRecommendConditionAndPopularity(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 30, "발라드", "남성")
	addMany(t, db, 10, "댄스", "여성")
	g, stop := fakeGemini(`{"genres":["발라드"],"gender":"male"}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "남자 발라드")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Songs) != 20 || res.Path != "gemini" {
		t.Fatalf("n=%d path=%s", len(res.Songs), res.Path)
	}
	for _, s := range res.Songs {
		if s.Genre != "발라드" || s.Gender != "남성" {
			t.Fatalf("unexpected %+v", s.Candidate)
		}
	}
	if res.Songs[0].Title != "발라드곡30" {
		t.Fatalf("first=%s", res.Songs[0].Title)
	}
}

func TestRecommendWithoutEmbeddings(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 25, "발라드", "남성")
	res, err := Recommend(context.Background(), deps(db, nil), User{}, "발라드")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Songs) != 20 || res.Path != "fallback" || res.Message != "간단 검색 결과예요" {
		t.Fatalf("n=%d path=%s msg=%q", len(res.Songs), res.Path, res.Message)
	}
}

func TestRecommendVagueQuery(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 25, "발라드", "남성")
	res, err := Recommend(context.Background(), deps(db, nil), User{}, "하이")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Songs) == 0 {
		t.Fatal("empty result for vague query")
	}
}

func TestRecommendExcludesMRAndLive(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 5, "발라드", "남성")
	addSong(t, db, tsong{name: "가시", artist: "버즈", genre: "발라드", gender: "남성", tj: 99, mr: true})
	addSong(t, db, tsong{name: "겁쟁이", artist: "버즈", genre: "발라드", gender: "남성", tj: 99, live: true})
	titles := func(text string) []string {
		res, err := Recommend(context.Background(), deps(db, nil), User{}, text)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range res.Songs {
			out = append(out, s.Title)
		}
		return out
	}
	if got := titles("발라드"); slices.Contains(got, "가시") || slices.Contains(got, "겁쟁이") {
		t.Fatalf("MR/live leaked: %v", got)
	}
	if got := titles("가시 MR"); !slices.Contains(got, "가시") {
		t.Fatalf("WantMR missing MR song: %v", got)
	}
}

func TestRecommendSeedSong(t *testing.T) {
	db := pkg.NewTestPG(t)
	seed := addSong(t, db, tsong{name: "동경", artist: "박효신", genre: "발라드", gender: "남성", tj: 5})
	near := addSong(t, db, tsong{name: "소야곡", artist: "이문세", genre: "발라드", gender: "남성", tj: 5})
	far := addSong(t, db, tsong{name: "멀다", artist: "먼가수", genre: "댄스", gender: "여성", tj: 5})
	addEmb(t, db, seed, axisVec(0, 1, 0))
	addEmb(t, db, near, axisVec(0, 1, 0.2))
	addEmb(t, db, far, axisVec(2, 3, 0))
	g, stop := fakeGemini(`{"songs":[{"title":"동경","artist":"박효신"}]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "동경 같은 노래")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Songs {
		if s.Title == "소야곡" {
			if len(s.Reasons) == 0 || s.Reasons[0] != "동경과 비슷" {
				t.Fatalf("reasons=%v", s.Reasons)
			}
			return
		}
	}
	t.Fatalf("near song missing: %+v", res.Songs)
}

func TestRecommendUsesPreference(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 20; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), genre: "발라드", gender: "남성", tj: 5, high: i%2 == 0})
	}
	var mid int64
	if err := db.QueryRow(`insert into member (email, provider) values ('a@b.c','test') returning member_id`).Scan(&mid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into member_preference (member_id, vocal_range) values ($1,'high')`, mid); err != nil {
		t.Fatal(err)
	}
	g, stop := fakeGemini(`{}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{MemberID: mid, Gender: "MALE", BirthYear: 1995}, "하이")
	if err != nil {
		t.Fatal(err)
	}
	if res.Message != "고음 자신 있음 기준으로 골랐어요" {
		t.Fatalf("msg=%q", res.Message)
	}
	for _, s := range res.Songs[:10] {
		if !slices.Contains(s.Tags, "high") {
			t.Fatalf("non-high song in top 10: %+v", s.Candidate)
		}
	}
}

func TestRecommendGeminiDownStillFast(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 25, "발라드", "남성")
	g, stop := fakeGemini(`{}`, parseTimeout+time.Second)
	defer stop()
	start := time.Now()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "발라드")
	if err != nil || len(res.Songs) == 0 || time.Since(start) > parseTimeout+500*time.Millisecond {
		t.Fatalf("err=%v n=%d took %v", err, len(res.Songs), time.Since(start))
	}
}

func TestRecommendEnrichesActionsAndPersonalSim(t *testing.T) {
	db := pkg.NewTestPG(t)
	var ids []int64
	for i := 0; i < 4; i++ {
		id := addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), genre: "발라드", gender: "남성", tj: 5})
		addEmb(t, db, id, axisVec(0, 1, 0))
		ids = append(ids, id)
	}
	for _, id := range ids[:3] { // the user's own actions, plus one same-age peer action on song 3
		mustExec(t, db, `insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score) values (7,'MALE',1995,$1,'x',2)`, id)
	}
	mustExec(t, db, `insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score) values (8,'MALE',1998,$1,'x',3)`, ids[3])
	mustExec(t, db, `insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score) values (9,'FEMALE',1995,$1,'x',9)`, ids[3])
	g, stop := fakeGemini(`{}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{MemberID: 7, Gender: "MALE", BirthYear: 1995}, "하이")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range res.Songs {
		if s.SongInfoID == ids[3] {
			found = true
			if s.Actions != 12 || s.GroupActions != 3 || s.PersonalSim < 0.99 {
				t.Fatalf("%+v", s.Candidate)
			}
		}
	}
	if !found {
		t.Fatal("song 3 missing from result")
	}
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func TestRecommendHardConditionsWithEmbeddings(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 25, "발라드", "남성")
	f := addSong(t, db, tsong{name: "여자댄스", artist: "여가수", genre: "댄스", gender: "여성", tj: 1})
	addEmb(t, db, f, axisVec(5, 6, 0)) // identical to the fake query vector
	g, stop := fakeGemini(`{"genres":["발라드"],"gender":"male"}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "남자 발라드")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Songs {
		if s.Title == "여자댄스" {
			t.Fatalf("female dance song ranked among %d results", len(res.Songs))
		}
	}
}

func TestRecommendRelaxesHardConditions(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 5, "발라드", "남성")
	for i := 0; i < 30; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("댄스%d", i), artist: fmt.Sprintf("댄서%d", i), genre: "댄스", gender: "여성", tj: float64(100 + i)})
	}
	g, stop := fakeGemini(`{"genres":["발라드"],"gender":"male"}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "남자 발라드")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Songs) != 20 {
		t.Fatalf("n=%d", len(res.Songs))
	}
	for _, s := range res.Songs[:5] {
		if s.Genre != "발라드" {
			t.Fatalf("filler outranked a true match: %+v", s.Candidate)
		}
	}
}

func titlesOf(res Result) []string {
	var out []string
	for _, s := range res.Songs {
		out = append(out, s.Title)
	}
	return out
}

func TestRecommendCompoundGenre(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "단일", artist: "가", genre: "발라드", gender: "남성", tj: 1})
	addSong(t, db, tsong{name: "복합", artist: "나", genre: "발라드, 국내드라마", gender: "남성", tj: 1})
	for i := 0; i < 5; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("댄스%d", i), artist: fmt.Sprintf("댄서%d", i), genre: "댄스", gender: "남성", tj: 100})
	}
	v, err := LoadVocab(context.Background(), db)
	if err != nil || !slices.Contains(v.Genres, "발라드") || !slices.Contains(v.Genres, "국내드라마") || slices.Contains(v.Genres, "발라드, 국내드라마") {
		t.Fatalf("vocab %v %v", v.Genres, err)
	}
	g, stop := fakeGemini(`{"genres":["발라드"]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "발라드")
	if err != nil {
		t.Fatal(err)
	}
	if got := titlesOf(res)[:2]; !slices.Contains(got, "복합") || !slices.Contains(got, "단일") {
		t.Fatalf("compound genre song not matched: %v", titlesOf(res))
	}
}

func TestRecommendArtistQueryReturnsAllSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 25; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: "아이유", genre: "발라드", gender: "여성", tj: float64(i)})
	}
	g, stop := fakeGemini(`{"artists":["아이유"]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "아이유 노래")
	if err != nil || len(res.Songs) != 20 {
		t.Fatalf("err=%v n=%d", err, len(res.Songs))
	}
}

func TestRecommendWantMRPrefersMRVersion(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "가시", artist: "버즈", genre: "발라드", gender: "남성", tj: 99})
	addSong(t, db, tsong{name: "가시", artist: "버즈", genre: "발라드", gender: "남성", tj: 1, mr: true})
	res, err := Recommend(context.Background(), deps(db, nil), User{}, "가시 MR")
	if err != nil || len(res.Songs) != 1 || !res.Songs[0].IsMR {
		t.Fatalf("err=%v %v", err, titlesOf(res))
	}
}

func TestRecommendSeedSongNotReturned(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "가시", artist: "버즈", genre: "발라드", gender: "남성", tj: 99})
	addMany(t, db, 5, "발라드", "남성")
	g, stop := fakeGemini(`{"songs":[{"title":"가시","artist":"버즈"}]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "가시 같은")
	if err != nil || len(res.Songs) == 0 || slices.Contains(titlesOf(res), "가시") {
		t.Fatalf("err=%v %v", err, titlesOf(res))
	}
}

func TestRecommendPopularityColumnCountsInTJ(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "A", artist: "가", genre: "발라드", gender: "남성", tj: 10})
	b := addSong(t, db, tsong{name: "B", artist: "나", genre: "발라드", gender: "남성", tj: 5})
	mustExec(t, db, `update song_info set popularity = 100 where song_info_id = $1`, b)
	res, err := Recommend(context.Background(), deps(db, nil), User{}, "발라드")
	if err != nil || titlesOf(res)[0] != "B" {
		t.Fatalf("err=%v %v", err, titlesOf(res))
	}
}

func TestRecommendSeedWithoutEmbedding(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "동경", artist: "박효신", genre: "발라드", gender: "남성", tj: 5})
	other := addSong(t, db, tsong{name: "소야곡", artist: "이문세", genre: "발라드", gender: "남성", tj: 5})
	addEmb(t, db, other, axisVec(0, 1, 0))
	g, stop := fakeGemini(`{"songs":[{"title":"동경","artist":"박효신"}]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "동경 같은 노래")
	if err != nil || len(res.Songs) == 0 {
		t.Fatalf("err=%v n=%d", err, len(res.Songs))
	}
}

func TestRecommendSongAndArtistStaysCapped(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "동경", artist: "박효신", genre: "발라드", gender: "남성", tj: 5})
	for i := 0; i < 25; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: "박효신", genre: "발라드", gender: "남성", tj: 5})
	}
	addMany(t, db, 25, "발라드", "남성")
	g, stop := fakeGemini(`{"songs":[{"title":"동경","artist":"박효신"}],"artists":["박효신"]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "박효신 동경 같은 노래")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, s := range res.Songs {
		if s.Artist == "박효신" {
			n++
		}
	}
	if n > 3 {
		t.Fatalf("박효신 flooded: %d", n)
	}
}

func TestRecommendTagsKeepsEveryTag(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 1; i <= 30; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("발라드%d", i), artist: fmt.Sprintf("가수%d", i), tj: float64(100 + i), tags: []string{"ballads"}})
	}
	for i := 1; i <= 5; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("캐롤%d", i), artist: fmt.Sprintf("캐롤가수%d", i), tj: float64(i), tags: []string{"carol"}})
	}
	res, err := RecommendTags(context.Background(), deps(db, nil), User{}, []string{"ballads", "carol"})
	require.NoError(t, err)
	carols := 0
	for _, s := range res.Songs {
		if strings.HasPrefix(s.Title, "캐롤") {
			carols++
		}
	}
	assert.Len(t, res.Songs, 20)
	assert.Equal(t, 5, carols)
}

func TestRecommendTagsVariesWithRand(t *testing.T) {
	db := pkg.NewTestPG(t)
	// 20 leaders above the other 60: only a shuffle inside the top 60 changes which songs show up.
	for i := 1; i <= 80; i++ {
		tj := 10.0
		if i <= 20 {
			tj = 1000
		}
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), tj: tj, tags: []string{"ballads"}})
	}
	pick := func(seed int64) []string {
		d := deps(db, nil)
		d.Rand = rand.New(rand.NewSource(seed))
		res, err := RecommendTags(context.Background(), d, User{}, []string{"ballads"})
		require.NoError(t, err)
		out := titlesOf(res)
		slices.Sort(out) // compare which songs, not their order
		return out
	}
	assert.NotEqual(t, pick(1), pick(2))
}

func TestRecommendTagsUsesVocalPref(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 1; i <= 20; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), tj: 10, tags: []string{"ballads"}})
	}
	addSong(t, db, tsong{name: "고음곡", artist: "고음가수", tj: 9, tags: []string{"ballads", "high"}})
	var mid int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('a@b.c', 'kakao', 'MALE', 1990) returning member_id`).Scan(&mid))
	mustExec(t, db, `insert into member_preference (member_id, vocal_range) values ($1,'high')`, mid)
	res, err := RecommendTags(context.Background(), deps(db, nil), User{MemberID: mid}, []string{"ballads"})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(res.Songs), 5)
	assert.Contains(t, titlesOf(res)[:5], "고음곡")
}

func TestRecommendTagsReasonAlwaysNamesTag(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addSong(t, db, tsong{name: "인기고음", artist: "가", tj: 10, tags: []string{"ballads", "high"}})
	mustExec(t, db, `update song_info set melon_likes = 100 where song_info_id = $1`, id)
	res, err := RecommendTags(context.Background(), deps(db, nil), User{}, []string{"ballads"})
	require.NoError(t, err)
	require.Len(t, res.Songs, 1)
	assert.Equal(t, "발라드", res.Songs[0].Reasons[0]) // 인기·요즘 차트·고음 would otherwise fill all 3 slots
	assert.LessOrEqual(t, len(res.Songs[0].Reasons), 3)
}

func TestRecommendTagsLabelFirstNoDuplicate(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addSong(t, db, tsong{name: "인기고음", artist: "가", tj: 10, tags: []string{"high"}})
	mustExec(t, db, `update song_info set melon_likes = 100 where song_info_id = $1`, id)
	res, err := RecommendTags(context.Background(), deps(db, nil), User{}, []string{"high"})
	require.NoError(t, err)
	require.Len(t, res.Songs, 1)
	rs := res.Songs[0].Reasons
	assert.Equal(t, TagLabel["high"], rs[0])
	n := 0
	for _, r := range rs {
		if r == TagLabel["high"] {
			n++
		}
	}
	assert.Equal(t, 1, n, "label must not repeat: %v", rs)
}

func TestRecommendTagsEmpty(t *testing.T) {
	res, err := RecommendTags(context.Background(), Deps{}, User{}, nil)
	require.NoError(t, err)
	assert.Empty(t, res.Songs)
}

func TestRecommendTagsSingGender(t *testing.T) {
	db := pkg.NewTestPG(t)
	n := 0
	for _, g := range []struct {
		gender string
		count  int
	}{{"남성", 10}, {"여성", 10}, {"혼성", 2}, {"", 3}, {"알 수 없음", 1}} {
		for i := 0; i < g.count; i++ {
			n++
			id := addSong(t, db, tsong{name: fmt.Sprintf("곡%d", n), artist: fmt.Sprintf("가수%d", n), gender: g.gender, tj: float64(n), tags: []string{"ballads"}})
			if g.gender == "" {
				mustExec(t, db, `update song_info set artist_gender = null where song_info_id = $1`, id)
			}
		}
	}
	var mid int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider, gender, birthyear) values ('a@b.c', 'kakao', 'MALE', 1990) returning member_id`).Scan(&mid))
	res, err := RecommendTags(context.Background(), deps(db, nil), User{MemberID: mid, Gender: "MALE"}, []string{"ballads"})
	require.NoError(t, err)
	assert.Len(t, res.Songs, 12)
	for _, s := range res.Songs {
		assert.Contains(t, []string{"남성", "혼성"}, s.Gender, s.Title)
	}
	// 고른 값이 토큰 성별보다 먼저
	mustExec(t, db, `insert into member_preference (member_id, sing_gender) values ($1, 'female')`, mid)
	res, err = RecommendTags(context.Background(), deps(db, nil), User{MemberID: mid, Gender: "MALE"}, []string{"ballads"})
	require.NoError(t, err)
	assert.Len(t, res.Songs, 12)
	for _, s := range res.Songs {
		assert.Contains(t, []string{"여성", "혼성"}, s.Gender, s.Title)
	}
	mustExec(t, db, `update member_preference set sing_gender = 'any' where member_id = $1`, mid)
	res, err = RecommendTags(context.Background(), deps(db, nil), User{MemberID: mid, Gender: "MALE"}, []string{"ballads"})
	require.NoError(t, err)
	assert.Len(t, res.Songs, 20)
	// 애플·게스트: 필터 없음
	res, err = RecommendTags(context.Background(), deps(db, nil), User{}, []string{"ballads"})
	require.NoError(t, err)
	assert.Len(t, res.Songs, 20)
}

func TestPersonalVectorAnonymous(t *testing.T) {
	db := pkg.NewTestPG(t)
	var ids []int64
	for i := 0; i < 4; i++ {
		id := addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), genre: "발라드", gender: "남성", tj: 5})
		addEmb(t, db, id, axisVec(0, 1, 0))
		ids = append(ids, id)
	}
	for _, id := range ids[:3] { // 애플 로그인: 성별·출생연도 없음
		mustExec(t, db, `insert into member_action (member_id, song_info_id, action_type, action_score) values (7,$1,'x',2)`, id)
	}
	mustExec(t, db, `insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score) values (8,'MALE',1995,$1,'x',3)`, ids[3])
	g, stop := fakeGemini(`{}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{MemberID: 7}, "하이")
	require.NoError(t, err)
	found := false
	for _, s := range res.Songs {
		if s.SongInfoID == ids[3] {
			found = true
			assert.GreaterOrEqual(t, s.PersonalSim, 0.99)
			assert.Zero(t, s.GroupActions) // 또래 점수는 여전히 성별·출생연도가 필요
		}
	}
	assert.True(t, found)
}

// "빅뱅 좋아하는데 빅뱅은 아닌 비슷한 분위기": Gemini answer is fixed, and puts 빅뱅 in artists too (worst case).
func TestRecommendLikeButNotArtist(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 20; i++ {
		id := addSong(t, db, tsong{name: fmt.Sprintf("빅뱅곡%d", i), artist: "빅뱅", genre: "댄스", gender: "남성", tj: float64(50 + i)})
		addEmb(t, db, id, axisVec(0, 1, 0.05))
	}
	for i := 0; i < 15; i++ {
		id := addSong(t, db, tsong{name: fmt.Sprintf("비슷곡%d", i), artist: fmt.Sprintf("비슷가수%d", i), genre: "댄스", gender: "남성", tj: 5})
		addEmb(t, db, id, axisVec(0, 1, 0.2))
		id = addSong(t, db, tsong{name: fmt.Sprintf("먼곡%d", i), artist: fmt.Sprintf("먼가수%d", i), genre: "발라드", gender: "여성", tj: 30})
		addEmb(t, db, id, axisVec(2, 3, 0))
	}
	g, stop := fakeGemini(`{"artists":["빅뱅"],"like_artists":["빅뱅"],"exclude_artists":["빅뱅"]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "빅뱅 좋아하는데 빅뱅은 아닌 비슷한 분위기")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(res.Songs), 10)
	for _, s := range res.Songs {
		assert.NotEqual(t, "빅뱅", s.Artist)
	}
	for _, s := range res.Songs[:5] {
		assert.True(t, strings.HasPrefix(s.Artist, "비슷가수"), "top 5: %v", titlesOf(res))
		assert.Contains(t, s.Reasons, "빅뱅과 비슷")
	}
}

func TestRecommendLikeArtistWithoutEmbeddings(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 10; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("빅뱅곡%d", i), artist: "빅뱅", genre: "댄스, 국내드라마", gender: "남성", tj: 100})
		addSong(t, db, tsong{name: fmt.Sprintf("댄스곡%d", i), artist: fmt.Sprintf("댄스남%d", i), genre: "댄스", gender: "남성", tj: float64(1 + i)})
	}
	for i := 0; i < 15; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("발라드곡%d", i), artist: fmt.Sprintf("발라드여%d", i), genre: "발라드", gender: "여성", tj: float64(50 + i)})
	}
	g, stop := fakeGemini(`{"like_artists":["빅뱅"],"exclude_artists":["빅뱅"]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "빅뱅 말고 빅뱅 같은 노래")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(res.Songs), 5)
	for _, s := range res.Songs {
		assert.NotEqual(t, "빅뱅", s.Artist)
	}
	for _, s := range res.Songs[:5] {
		assert.True(t, s.Genre == "댄스" && s.Gender == "남성", "top 5: %v", titlesOf(res))
	}
}

func TestPersonalVectorIgnoresUnknown(t *testing.T) {
	db := pkg.NewTestPG(t)
	var ids []int64
	for i := 0; i < 4; i++ {
		id := addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i)})
		addEmb(t, db, id, axisVec(0, 1, 0))
		ids = append(ids, id)
	}
	for _, id := range ids[:3] {
		mustExec(t, db, `insert into member_action (member_id, song_info_id, action_type, action_score, created_at) values (7,$1,'KEEP',2, now() - interval '1 day')`, id)
	}
	// 100 newer UNKNOWN marks must not push the KEEP signals out of the latest-100 window
	mustExec(t, db, `insert into member_action (member_id, song_info_id, action_type, action_score) select 7, $1, 'UNKNOWN', 0 from generate_series(1,100)`, ids[3])
	pv, err := personalVector(context.Background(), db, User{MemberID: 7})
	if err != nil || pv == nil {
		t.Fatalf("pv=%v err=%v", pv != nil, err)
	}
}

func TestProfileCountsGenreAndTags(t *testing.T) {
	db := pkg.NewTestPG(t)
	a := addSong(t, db, tsong{name: "a", artist: "x", genre: "발라드, 댄스", tags: []string{"dance", "high"}})
	b := addSong(t, db, tsong{name: "b", artist: "y", genre: "발라드", tags: []string{"ballads", "low"}})
	got, err := Profile(context.Background(), db, []int64{a, b})
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"g:발라드": 2, "g:댄스": 1, "t:dance": 1, "t:ballads": 1}, got)
}

func TestOverlap(t *testing.T) {
	assert.Equal(t, 1, Overlap(map[string]int{"g:발라드": 2, "t:x": 1}, map[string]int{"g:발라드": 1}))
}

func TestRecommendTagsDrawsFromKnownSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 400; i++ { // more known songs than condLimit (300): the pool must be a random draw, not the top 300 by TJ
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), tj: float64(i), likes: 20000, tags: []string{"ballads"}})
	}
	addSong(t, db, tsong{name: "덜유명", artist: "덜유명가수", tj: 1000, likes: 10, tags: []string{"ballads"}})
	seen := map[string]bool{}
	for seed := int64(0); seed < 5; seed++ {
		d := deps(db, nil)
		d.Rand = rand.New(rand.NewSource(seed))
		res, err := RecommendTags(context.Background(), d, User{}, []string{"ballads"})
		require.NoError(t, err)
		for _, s := range res.Songs {
			assert.NotEqual(t, "덜유명", s.Title)
			seen[s.Title] = true
		}
	}
	low := 0
	for i := 0; i < 100; i++ { // the 100 lowest-TJ known songs were never reachable before
		if seen[fmt.Sprintf("곡%d", i)] {
			low++
		}
	}
	assert.Greater(t, low, 0)
}

func TestRecommendKnownFillerBelowTrueMatch(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 5, "발라드", "남성") // true matches, all under the threshold
	for i := 0; i < 30; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("댄스%d", i), artist: fmt.Sprintf("댄서%d", i), genre: "댄스", gender: "여성", tj: float64(100 + i), likes: 50000})
	}
	g, stop := fakeGemini(`{"genres":["발라드"],"gender":"male"}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "남자 발라드")
	require.NoError(t, err)
	require.Len(t, res.Songs, 20)
	for _, s := range res.Songs[:5] {
		assert.Equal(t, "발라드", s.Genre, "known filler outranked a lesser-known true match: %s", s.Title)
	}
}

func TestConditionQueryPopularKeepsTopHits(t *testing.T) {
	db := pkg.NewTestPG(t)
	top := map[int64]bool{}
	for i := 0; i < 400; i++ {
		id := addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), tj: float64(i), likes: 20000})
		if i >= 100 {
			top[id] = true
		}
	}
	p := pool{}
	_, err := conditionQuery(context.Background(), db, p, Query{Popular: true}, true)
	require.NoError(t, err)
	require.Len(t, p, 300)
	for id := range p {
		assert.True(t, top[id], "a 인기 query must draw the top 300 known songs, got id %d", id)
	}
}

// addMember makes a member who keeps the given songs in one list.
func addMember(t *testing.T, db *sql.DB, keeps ...int64) int64 {
	t.Helper()
	var mid, kl int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider) values ($1,'test') returning member_id`, fmt.Sprintf("m%d@t.t", songSeq.Add(1))).Scan(&mid))
	require.NoError(t, db.QueryRow(`insert into keep_list (member_id, keep_name) values ($1,'플리') returning keep_list_id`, mid).Scan(&kl))
	for _, id := range keeps {
		mustExec(t, db, `insert into keep_song (keep_list_id, song_info_id, song_number) values ($1,$2,1)`, kl, id)
	}
	return mid
}

// popTagPool adds 40 ENG and 20 KOR known "dance" songs; ENG songs chart higher.
func popTagPool(t *testing.T, db *sql.DB) {
	for i := 0; i < 40; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("팝%d", i), artist: fmt.Sprintf("팝가수%d", i), tj: float64(100 + i), likes: 20000, tags: []string{"dance"}, country: "ENG"})
	}
	for i := 0; i < 20; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("국내%d", i), artist: fmt.Sprintf("국내가수%d", i), tj: float64(i), likes: 20000, tags: []string{"dance"}, country: "KOR"})
	}
}

func popCount(t *testing.T, d Deps, u User) (pop, n int) {
	t.Helper()
	res, err := RecommendTags(context.Background(), d, u, []string{"dance"})
	require.NoError(t, err)
	for _, s := range res.Songs {
		if strings.HasPrefix(s.Title, "팝") {
			pop++
		}
	}
	return pop, len(res.Songs)
}

func TestRecommendTagsGuestGetsNoPop(t *testing.T) {
	db := pkg.NewTestPG(t)
	popTagPool(t, db)
	d := deps(db, nil)
	d.Rand = rand.New(rand.NewSource(1))
	pop, n := popCount(t, d, User{})
	assert.Equal(t, 0, pop)
	assert.Equal(t, 20, n)
}

func TestRecommendTagsFewRecordsNoPop(t *testing.T) {
	db := pkg.NewTestPG(t)
	popTagPool(t, db)
	var keeps []int64
	for i := 0; i < PopMinSongs-1; i++ { // all pop, but too few to trust
		keeps = append(keeps, addSong(t, db, tsong{name: fmt.Sprintf("담은팝%d", i), artist: "x", country: "ENG"}))
	}
	d := deps(db, nil)
	d.Rand = rand.New(rand.NewSource(1))
	pop, _ := popCount(t, d, User{MemberID: addMember(t, db, keeps...)})
	assert.Equal(t, 0, pop)
}

func TestRecommendTagsPopShareFollowsKeepsAndSings(t *testing.T) {
	db := pkg.NewTestPG(t)
	popTagPool(t, db)
	var keeps []int64
	for i := 0; i < 7; i++ {
		keeps = append(keeps, addSong(t, db, tsong{name: fmt.Sprintf("담은국내%d", i), artist: "x", country: "KOR"}))
	}
	keeps = append(keeps, addSong(t, db, tsong{name: "담은팝1", artist: "y", country: "ENG"}), addSong(t, db, tsong{name: "담은제이팝", artist: "z", country: "JPN"}))
	mid := addMember(t, db, keeps...)
	sung := addSong(t, db, tsong{name: "부른팝", artist: "w", country: "ENG"})
	mustExec(t, db, `insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score) values ($1,'MALE',1995,$2,'SING',3)`, mid, sung)
	for seed := int64(0); seed < 3; seed++ { // 3 of 10 songs are pop: 6 of 20
		d := deps(db, nil)
		d.Rand = rand.New(rand.NewSource(seed))
		pop, n := popCount(t, d, User{MemberID: mid})
		assert.Equal(t, 6, pop)
		assert.Equal(t, 20, n)
	}
}

func TestRecommendTagsKeepsTasteTop20(t *testing.T) {
	db := pkg.NewTestPG(t)
	var mine []int64
	for i := 0; i < 3; i++ {
		id := addSong(t, db, tsong{name: fmt.Sprintf("들은곡%d", i), artist: "x", country: "KOR"})
		addEmb(t, db, id, axisVec(0, 1, 0))
		mine = append(mine, id)
	}
	mid := addMember(t, db)
	for _, id := range mine {
		mustExec(t, db, `insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score) values ($1,'MALE',1995,$2,'SING',3)`, mid, id)
	}
	for i := 0; i < 20; i++ {
		id := addSong(t, db, tsong{name: fmt.Sprintf("취향%d", i), artist: fmt.Sprintf("취향가수%d", i), likes: 20000, tags: []string{"dance"}, country: "KOR"})
		addEmb(t, db, id, axisVec(0, 1, 0))
	}
	for i := 0; i < 40; i++ {
		id := addSong(t, db, tsong{name: fmt.Sprintf("남%d", i), artist: fmt.Sprintf("남가수%d", i), tj: 100, likes: 20000, tags: []string{"dance"}, country: "KOR"})
		addEmb(t, db, id, axisVec(1, 0, 0))
	}
	for seed := int64(0); seed < 3; seed++ {
		d := deps(db, nil)
		d.Rand = rand.New(rand.NewSource(seed))
		res, err := RecommendTags(context.Background(), d, User{MemberID: mid}, []string{"dance"})
		require.NoError(t, err)
		require.Len(t, res.Songs, 20)
		for _, s := range res.Songs {
			assert.True(t, strings.HasPrefix(s.Title, "취향"), "off-taste song in the 20: %s", s.Title)
		}
	}
}

func TestRecommendTagsPopTagKeepsPop(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 20; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("팝송%d", i), artist: fmt.Sprintf("팝송가수%d", i), likes: 20000, tags: []string{"pop"}, country: "ENG"})
	}
	d := deps(db, nil)
	d.Rand = rand.New(rand.NewSource(1))
	res, err := RecommendTags(context.Background(), d, User{}, []string{"pop"}) // a guest who picks 팝송 still gets them
	require.NoError(t, err)
	assert.Len(t, res.Songs, 20)
}

// song_info keeps the same song as several rows (normal, MR, live, re-listed); none of them may come back as "similar".
func TestRecommendSeedDuplicateRowsNotReturned(t *testing.T) {
	db := pkg.NewTestPG(t)
	a := addSong(t, db, tsong{name: "뱅뱅뱅 (Bang Bang Bang)", artist: "빅뱅", genre: "댄스", gender: "남성", likes: 174585})
	b := addSong(t, db, tsong{name: "뱅뱅뱅 (Bang Bang Bang)", artist: "빅뱅", genre: "댄스", gender: "남성", likes: 174596})
	near := addSong(t, db, tsong{name: "IDOL", artist: "방탄소년단", genre: "댄스", gender: "남성", likes: 267166})
	addEmb(t, db, a, axisVec(0, 1, 0))
	addEmb(t, db, b, axisVec(0, 1, 0))
	addEmb(t, db, near, axisVec(0, 1, 0.2))
	g, stop := fakeGemini(`{"songs":[{"title":"뱅뱅뱅","artist":"빅뱅"}]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "빅뱅의 뱅뱅뱅과 비슷한 노래")
	if err != nil || len(res.Songs) == 0 || slices.Contains(titlesOf(res), "뱅뱅뱅 (Bang Bang Bang)") {
		t.Fatalf("err=%v %v", err, titlesOf(res))
	}
}

// Among equally matching rows the seed is the one with the most Melon likes, so its neighbours come from the real song.
func TestRecommendSeedPrefersMostLikedRow(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "뱅뱅뱅", artist: "빅뱅", genre: "댄스", gender: "남성", likes: 10}) // no embedding
	main := addSong(t, db, tsong{name: "뱅뱅뱅", artist: "빅뱅", genre: "댄스", gender: "남성", likes: 174596})
	near := addSong(t, db, tsong{name: "IDOL", artist: "방탄소년단", genre: "댄스", gender: "남성", likes: 267166})
	addEmb(t, db, main, axisVec(0, 1, 0))
	addEmb(t, db, near, axisVec(0, 1, 0.2))
	g, stop := fakeGemini(`{"songs":[{"title":"뱅뱅뱅","artist":"빅뱅"}]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "빅뱅의 뱅뱅뱅과 비슷한 노래")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Songs {
		if s.Title == "IDOL" && len(s.Reasons) > 0 && s.Reasons[0] == "뱅뱅뱅과 비슷" {
			return
		}
	}
	t.Fatalf("IDOL not seeded from the liked row: %+v", res.Songs)
}

// popDance adds 25 Korean and 25 more popular foreign dance songs, so an uncapped answer would be all pop.
func popDance(t *testing.T, db *sql.DB) {
	for i := 0; i < 25; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("가요%d", i), artist: fmt.Sprintf("가요가수%d", i), genre: "댄스", gender: "남성", likes: 20000, country: "KOR"})
		addSong(t, db, tsong{name: fmt.Sprintf("팝%d", i), artist: fmt.Sprintf("팝가수%d", i), genre: "댄스", gender: "남성", tj: 100, likes: 200000, country: "ENG"})
	}
}

func foreignCount(res Result) int {
	n := 0
	for _, s := range res.Songs {
		if Foreign(s.Candidate) {
			n++
		}
	}
	return n
}

func TestRecommendGuestGetsNoPopUnlessAsked(t *testing.T) {
	db := pkg.NewTestPG(t)
	popDance(t, db)
	for q, wantPop := range map[string]bool{
		`{"genres":["댄스"]}`:                         false,
		`{"genres":["댄스"],"country":"ENG"}`:         true,
		`{"genres":["댄스"],"tags":["pop"]}`:          true,
		`{"genres":["댄스"],"like_artists":["팝가수3"]}`: true,
		`{"genres":["댄스"],"artists":["가요가수3"]}`:     false,
	} {
		g, stop := fakeGemini(q, 0)
		res, err := Recommend(context.Background(), deps(db, g), User{}, "신나는 노래 "+q)
		stop()
		require.NoError(t, err)
		require.NotEmpty(t, res.Songs, q) // a named artist is a hard condition: 가요가수3 has one song
		assert.Equal(t, wantPop, foreignCount(res) > 0, "%s: %v", q, titlesOf(res))
	}
}

func TestRecommendPopFillsOnlyWhenKoreanRunsOut(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 5; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("가요%d", i), artist: fmt.Sprintf("가요가수%d", i), genre: "댄스", likes: 20000, country: "KOR"})
	}
	for i := 0; i < 25; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("팝%d", i), artist: fmt.Sprintf("팝가수%d", i), genre: "댄스", tj: 100, likes: 200000, country: "ENG"})
	}
	g, stop := fakeGemini(`{"genres":["댄스"]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{}, "신나는 노래")
	require.NoError(t, err)
	require.Len(t, res.Songs, 20)
	for i, s := range res.Songs {
		assert.Equal(t, i >= 5, Foreign(s.Candidate), "%d %s", i, s.Title)
	}
}

func TestRecommendMemberPopShare(t *testing.T) {
	db := pkg.NewTestPG(t)
	popDance(t, db)
	var keeps []int64
	for i := 0; i < 10; i++ { // 3 of 10 kept songs are pop: 6 of 20
		c := "KOR"
		if i < 3 {
			c = "ENG"
		}
		keeps = append(keeps, addSong(t, db, tsong{name: fmt.Sprintf("담은곡%d", i), artist: "담은가수", genre: "발라드", country: c}))
	}
	mid := addMember(t, db, keeps...)
	g, stop := fakeGemini(`{"genres":["댄스"]}`, 0)
	defer stop()
	res, err := Recommend(context.Background(), deps(db, g), User{MemberID: mid}, "신나는 노래")
	require.NoError(t, err)
	require.Len(t, res.Songs, 20)
	assert.Equal(t, 6, foreignCount(res), "%v", titlesOf(res))
}

func TestRecommendSeedSongByEnglishName(t *testing.T) {
	db := pkg.NewTestPG(t)
	seed := addSong(t, db, tsong{name: "봄날", artist: "방탄소년단", genre: "발라드", gender: "남성", tj: 5, likes: 9})
	near := addSong(t, db, tsong{name: "소야곡", artist: "이문세", genre: "발라드", gender: "남성", tj: 5})
	mustExec(t, db, `insert into song_foreign_name (song_info_id, name_en, artist_en) values ($1, 'Spring Day', 'BTS')`, seed)
	addEmb(t, db, seed, axisVec(0, 1, 0))
	addEmb(t, db, near, axisVec(0, 1, 0.2))
	for _, reply := range []string{`{"songs":[{"title":"Spring Day","artist":"BTS"}]}`, `{"songs":[{"title":"spring day","artist":""}]}`, `{"songs":[{"title":"Spring Day","artist":"방탄소년단"}]}`} {
		g, stop := fakeGemini(reply, 0)
		res, err := Recommend(context.Background(), deps(db, g), User{}, "songs like Spring Day")
		stop()
		require.NoError(t, err)
		i := slices.IndexFunc(res.Songs, func(s Scored) bool { return s.Title == "소야곡" })
		require.GreaterOrEqual(t, i, 0, reply)
		assert.Equal(t, "봄날과 비슷", res.Songs[i].Reasons[0], reply)
	}
}

// A question in Hangul is read by the Korean rules even in a foreign app.
func TestRecommendForeignOnlyWithoutHangul(t *testing.T) {
	db := pkg.NewTestPG(t)
	for _, c := range []struct {
		text    string
		foreign bool
		want    bool
	}{{"high songs", true, true}, {"high songs", false, false}, {"노래", true, false}} {
		var system string
		g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "karaoke") {
				system = string(b)
			}
			geminiReply(w, `{}`)
		})
		_, err := Recommend(context.Background(), deps(db, g), User{Foreign: c.foreign}, c.text)
		srv.Close()
		require.NoError(t, err)
		assert.Equal(t, c.want, strings.Contains(system, "Vietnamese"), "%+v", c)
	}
}

// "Spring Day" must not settle for a lookalike title when it is the official English name of a song.
func TestSeedPrefersExactEnglishName(t *testing.T) {
	db := pkg.NewTestPG(t)
	spring := addSong(t, db, tsong{name: "봄날", artist: "방탄소년단", genre: "발라드", tj: 5, likes: 1})
	addSong(t, db, tsong{name: "Spring Day's Rain", artist: "딴가수", genre: "발라드", tj: 5, likes: 9})
	mustExec(t, db, `insert into song_foreign_name (song_info_id, name_en, artist_en) values ($1, 'Spring Day', 'BTS')`, spring)
	seeds, err := addSeedCandidates(context.Background(), db, pool{}, Query{Songs: []SongRef{{"Spring Day", ""}}})
	require.NoError(t, err)
	assert.Equal(t, []string{DedupeKey("봄날", "방탄소년단")}, seeds)

	addSong(t, db, tsong{name: "Spring Day", artist: "팝가수", genre: "팝송", tj: 5}) // the title itself still comes first
	seeds, err = addSeedCandidates(context.Background(), db, pool{}, Query{Songs: []SongRef{{"Spring Day", ""}}})
	require.NoError(t, err)
	assert.Equal(t, []string{DedupeKey("Spring Day", "팝가수")}, seeds)
}

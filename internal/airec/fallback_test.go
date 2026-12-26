package airec

import (
	"context"
	"database/sql"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SingSong-Server/internal/pkg"
)

var testVocab = Vocab{Genres: []string{"발라드", "댄스"}, Countries: []string{"한국", "일본", "해외"}}

func TestFallbackEasyMaleBallad(t *testing.T) {
	q := ParseFallback(context.Background(), nil, testVocab, "쉬운 남자 발라드")
	if q.Difficulty != "easy" || q.Gender != "male" || !reflect.DeepEqual(q.Genres, []string{"발라드"}) {
		t.Fatalf("%+v", q)
	}
}

func TestFallback2000sBreakup(t *testing.T) {
	q := ParseFallback(context.Background(), nil, testVocab, "2000년대 이별 노래")
	if q.YearFrom != 2000 || q.YearTo != 2009 || !reflect.DeepEqual(q.Tags, []string{"breakup"}) {
		t.Fatalf("%+v", q)
	}
	q = ParseFallback(context.Background(), nil, testVocab, "90년대 일본")
	if q.YearFrom != 1990 || q.YearTo != 1999 || q.Country != "일본" {
		t.Fatalf("%+v", q)
	}
}

func TestFallbackArtist(t *testing.T) {
	db := pkg.NewTestPG(t)
	if _, err := db.Exec(`insert into song_info (song_name, artist_name, song_number) values ('Magnetic','라이즈',1)`); err != nil {
		t.Fatal(err)
	}
	q := ParseFallback(context.Background(), db, testVocab, "라이즈 노래")
	if !reflect.DeepEqual(q.Artists, []string{"라이즈"}) {
		t.Fatalf("%+v", q)
	}
}

func TestFallbackUnknownArtistStillReturnsQuery(t *testing.T) {
	db := pkg.NewTestPG(t)
	q := ParseFallback(context.Background(), db, testVocab, "엠씨더맥스")
	if q.HasConditions() {
		t.Fatalf("%+v", q)
	}
}

func TestFallbackKeywordFalsePositives(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i, a := range []string{"여자친구", "Mr.Children"} {
		if _, err := db.Exec(`insert into song_info (song_name, artist_name, song_number) values ('s',$1,$2)`, a, i+1); err != nil {
			t.Fatal(err)
		}
	}
	v := Vocab{Genres: []string{"랩/힙합", "발라드"}}
	ctx := context.Background()
	q := ParseFallback(ctx, db, v, "여자친구 노래")
	if !reflect.DeepEqual(q.Artists, []string{"여자친구"}) || q.Gender != "" {
		t.Fatalf("%+v", q)
	}
	if q = ParseFallback(ctx, db, v, "보헤미안 랩소디"); len(q.Genres) != 0 {
		t.Fatalf("%+v", q)
	}
	q = ParseFallback(ctx, db, v, "Mr.Children 노래")
	if !reflect.DeepEqual(q.Artists, []string{"Mr.Children"}) || q.WantMR {
		t.Fatalf("%+v", q)
	}
	if q = ParseFallback(ctx, db, v, "랩 추천"); !reflect.DeepEqual(q.Genres, []string{"랩/힙합"}) {
		t.Fatalf("%+v", q)
	}
	if q = ParseFallback(ctx, nil, v, "비오는 날"); !reflect.DeepEqual(q.Tags, []string{"rainy"}) {
		t.Fatalf("%+v", q)
	}
}

func TestFallbackArtistTokenWithParticle(t *testing.T) {
	db := pkg.NewTestPG(t)
	mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('동경','박효신',1)`)
	if q := ParseFallback(context.Background(), db, testVocab, "박효신의 노래"); !reflect.DeepEqual(q.Artists, []string{"박효신"}) {
		t.Fatalf("%+v", q)
	}
	if q := ParseFallback(context.Background(), db, testVocab, "박효신 동경과 비슷한"); !reflect.DeepEqual(q.Songs, []SongRef{{"동경", "박효신"}}) {
		t.Fatalf("%+v", q) // the named song is the reference (TestFallbackNamedSong)
	}
}

func TestFallbackCountryCodes(t *testing.T) {
	v := Vocab{Countries: []string{"KOR", "ENG", "JPN"}}
	if q := ParseFallback(context.Background(), nil, v, "일본 노래"); q.Country != "JPN" {
		t.Fatalf("%+v", q)
	}
	if q := ParseFallback(context.Background(), nil, v, "팝송 추천"); q.Country != "ENG" {
		t.Fatalf("%+v", q)
	}
}

// 운영 평가(2026-12-07)에서 대체 경로가 흔한 단어를 가수·성별로 잡은 문장들.
func TestFallbackEverydayWordsAreNotArtists(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i, a := range []string{"신나", "오늘", "(여자)아이들", "버즈", "이하이"} {
		mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('s',$1,$2)`, a, i+1)
	}
	v := Vocab{Genres: []string{"트로트", "댄스"}}
	ctx := context.Background()
	q := ParseFallback(ctx, db, v, "신나는 트로트")
	if len(q.Artists) != 0 || !reflect.DeepEqual(q.Genres, []string{"트로트"}) || !reflect.DeepEqual(q.Tags, []string{"dance"}) {
		t.Fatalf("신나는 트로트: %+v", q)
	}
	if q = ParseFallback(ctx, db, v, "오늘 너무 우울해"); len(q.Artists) != 0 {
		t.Fatalf("오늘 너무 우울해: %+v", q)
	}
	q = ParseFallback(ctx, db, v, "90년대 여자 가수 노래")
	if len(q.Artists) != 0 || q.Gender != "female" || q.YearFrom != 1990 {
		t.Fatalf("90년대 여자 가수 노래: %+v", q)
	}
	if q = ParseFallback(ctx, db, v, "버즈 노래"); !reflect.DeepEqual(q.Artists, []string{"버즈"}) {
		t.Fatalf("버즈 노래: %+v", q) // 흔한 단어가 아닌 두 글자 가수는 그대로 찾는다
	}
	if q = ParseFallback(ctx, db, v, "이하이 신나는 노래"); !reflect.DeepEqual(q.Artists, []string{"이하이"}) {
		t.Fatalf("이하이: %+v", q) // 조사 글자로 끝나는 이름도 원래 토큰으로 찾는다
	}
}

func TestFallbackGirlfriendIsNotFemale(t *testing.T) {
	q := ParseFallback(context.Background(), nil, testVocab, "여자친구랑 헤어진 남자가 부를 노래")
	if q.Gender != "male" || !reflect.DeepEqual(q.Tags, []string{"breakup"}) {
		t.Fatalf("%+v", q)
	}
}

// 운영 장르는 "성인가요/트로트", "R&B/Soul"처럼 묶여 있다(2026-12-07 평가에서 "신나는 트로트"가 트로트 조건 없이 나옴).
func TestFallbackCompoundGenres(t *testing.T) {
	v := Vocab{Genres: []string{"성인가요/트로트", "R&B/Soul", "랩/힙합", "발라드"}}
	ctx := context.Background()
	for in, want := range map[string]string{"신나는 트로트": "성인가요/트로트", "알앤비 노래": "R&B/Soul", "힙합": "랩/힙합", "발라드": "발라드"} {
		if q := ParseFallback(ctx, nil, v, in); !reflect.DeepEqual(q.Genres, []string{want}) {
			t.Errorf("%s: %+v", in, q.Genres)
		}
	}
}

func TestFallbackExcludeArtist(t *testing.T) {
	db := pkg.NewTestPG(t)
	mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('거짓말','빅뱅',1)`)
	q := ParseFallback(context.Background(), db, testVocab, "빅뱅 말고 발라드")
	if len(q.Artists) != 0 || !reflect.DeepEqual(q.ExcludeArtists, []string{"빅뱅"}) || len(q.LikeArtists) != 0 || !reflect.DeepEqual(q.Genres, []string{"발라드"}) {
		t.Fatalf("%+v", q)
	}
	q = ParseFallback(context.Background(), db, testVocab, "빅뱅 좋아하는데 빅뱅은 아닌 비슷한 분위기")
	if len(q.Artists) != 0 || !reflect.DeepEqual(q.ExcludeArtists, []string{"빅뱅"}) || !reflect.DeepEqual(q.LikeArtists, []string{"빅뱅"}) {
		t.Fatalf("%+v", q)
	}
	q = ParseFallback(context.Background(), db, testVocab, "빅뱅 노래") // no negation: unchanged
	if !reflect.DeepEqual(q.Artists, []string{"빅뱅"}) || len(q.ExcludeArtists) != 0 {
		t.Fatalf("%+v", q)
	}
}

func TestFallbackNegationMustFollowArtist(t *testing.T) {
	db := pkg.NewTestPG(t)
	mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('좋은 날','아이유',1)`)
	q := ParseFallback(context.Background(), db, testVocab, "아이유 노래 중 이별 말고 신나는 거")
	if !reflect.DeepEqual(q.Artists, []string{"아이유"}) || len(q.ExcludeArtists) != 0 {
		t.Fatalf("%+v", q)
	}
}

// 2026-12-21 평가: 감탄사가 가수로 잡히고, "X 같은/스타일"은 X 노래만, "X의 곡과 비슷한"은 그 곡까지 다시 나왔다.
func fallbackDB(t *testing.T) *sql.DB {
	db := pkg.NewTestPG(t)
	for i, s := range [][2]string{{"JJ", "흠"}, {"뱅뱅뱅 (Bang Bang Bang)", "빅뱅"}, {"거짓말", "빅뱅"}, {"Shoot Me", "데이식스"},
		{"거리에서", "성시경"}, {"그날처럼", "장덕철"}, {"청혼", "노을"}, {"너를 위해", "임재범"}, {"고해", "임재범"}, {"좋은 날", "아이유"}, {"s", "스타일"}, {"s", "느낌"}} { // 스타일·느낌 are artists too
		mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ($1,$2,$3)`, s[0], s[1], i+1)
	}
	return db
}

func TestFallbackInterjectionIsNotArtist(t *testing.T) {
	q := ParseFallback(context.Background(), fallbackDB(t), testVocab, "흠 나 빅뱅 노래 좋아하는데 빅뱅은 아닌 비슷한 분위기의 노래 추천해줘")
	if len(q.Artists) != 0 || !reflect.DeepEqual(q.ExcludeArtists, []string{"빅뱅"}) || !reflect.DeepEqual(q.LikeArtists, []string{"빅뱅"}) {
		t.Fatalf("%+v", q)
	}
}

func TestFallbackLikeArtist(t *testing.T) {
	db, ctx := fallbackDB(t), context.Background()
	for in, want := range map[string][]string{
		"데이식스 같은 밴드 노래":               {"데이식스"},
		"성시경 스타일 발라드":                 {"성시경"},
		"장덕철 노을 vos와 비슷한 노래":          {"장덕철", "노을"},
		"발라드 추천 장덕철 노을 vos 같은 느낌의 노래": {"장덕철", "노을"},
	} {
		if q := ParseFallback(ctx, db, testVocab, in); len(q.Artists) != 0 || !reflect.DeepEqual(q.LikeArtists, want) || len(q.ExcludeArtists) != 0 {
			t.Errorf("%s: %+v", in, q)
		}
	}
	if q := ParseFallback(ctx, db, testVocab, "아이유 노래 중 이별 같은 거"); !reflect.DeepEqual(q.Artists, []string{"아이유"}) || len(q.LikeArtists) != 0 {
		t.Errorf("likeness far from the artist keeps the artist: %+v", q)
	}
}

func TestFallbackNamedSong(t *testing.T) {
	db, ctx := fallbackDB(t), context.Background()
	for in, want := range map[string]SongRef{
		"빅뱅의 뱅뱅뱅과 비슷한 노래를 추천해줘": {"뱅뱅뱅 (Bang Bang Bang)", "빅뱅"},
		"임재범 너를 위해처럼 고음 터지는 노래": {"너를 위해", "임재범"},
	} {
		if q := ParseFallback(ctx, db, testVocab, in); len(q.Artists) != 0 || !reflect.DeepEqual(q.Songs, []SongRef{want}) {
			t.Errorf("%s: %+v", in, q)
		}
	}
	if q := ParseFallback(ctx, db, testVocab, "빅뱅 노래 중 거짓말 말고"); len(q.Songs) != 0 {
		t.Errorf("no likeness, no seed: %+v", q)
	}
}

// 운영 DB는 NewJeans·IU처럼 영문 이름만 있거나 IVE(아이브)처럼 괄호 안에만 한글이 있다.
func TestFallbackKoreanNameOfLatinArtist(t *testing.T) {
	db, ctx := pkg.NewTestPG(t), context.Background()
	for i, a := range []string{"NewJeans", "IVE(아이브)(Feat.Saweetie)", "IVE(아이브)", "IU(Feat.SUGA)"} {
		mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('s',$1,$2)`, a, i+1)
	}
	for in, want := range map[string]Query{
		"뉴진스 느낌 나는 노래": {LikeArtists: []string{"NewJeans"}},
		"뉴진스랑 비슷한 노래":  {LikeArtists: []string{"NewJeans"}},
		"뉴진스 노래":       {Artists: []string{"NewJeans"}},
		"아이브 노래":       {Artists: []string{"IVE(아이브)"}},
	} {
		if q := ParseFallback(ctx, db, testVocab, in); !reflect.DeepEqual(q.Artists, want.Artists) || !reflect.DeepEqual(q.LikeArtists, want.LikeArtists) {
			t.Errorf("%s: %+v", in, q)
		}
	}
	if got := resolveArtists(ctx, db, []string{"뉴진스", "아이브"}); !reflect.DeepEqual(got, []string{"NewJeans", "IVE(아이브)"}) {
		t.Errorf("gemini names: %v", got)
	}
}

// "여자친구랑 헤어진"은 사람이고, "여자친구 노래"·"여자친구랑 비슷한"은 가수 여자친구다.
func TestFallbackGirlfriendPersonVsGroup(t *testing.T) {
	db, ctx := pkg.NewTestPG(t), context.Background()
	mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('시간을 달려서','여자친구',1)`)
	q := ParseFallback(ctx, db, testVocab, "여자친구랑 헤어진 남자가 부를 노래")
	if len(q.Artists)+len(q.LikeArtists) != 0 || q.Gender != "male" || !reflect.DeepEqual(q.Tags, []string{"breakup"}) {
		t.Errorf("person: %+v", q)
	}
	if q = ParseFallback(ctx, db, testVocab, "여자친구한테 불러줄 노래"); len(q.Artists)+len(q.LikeArtists) != 0 {
		t.Errorf("person: %+v", q)
	}
	if q = ParseFallback(ctx, db, testVocab, "여자친구 노래"); !reflect.DeepEqual(q.Artists, []string{"여자친구"}) {
		t.Errorf("group: %+v", q)
	}
	if q = ParseFallback(ctx, db, testVocab, "여자친구랑 비슷한 노래"); !reflect.DeepEqual(q.LikeArtists, []string{"여자친구"}) {
		t.Errorf("group: %+v", q)
	}
}

func TestArtistAlias(t *testing.T) {
	for in, want := range map[string]string{"비투비": "BTOB", "BTS": "방탄소년단", "Stray Kids": "스트레이 키즈", "아무개": ""} {
		if got := ArtistAlias(in); got != want {
			t.Errorf("ArtistAlias(%q) = %q, want %q", in, got, want)
		}
	}
	for k := range artistAlias { // ArtistAlias lowers the typed name and drops spaces, so any other key can never match
		if k != strings.ToLower(strings.Join(strings.Fields(k), "")) {
			t.Errorf("key %q must be lower case without spaces", k)
		}
	}
}

// Singers are filed as "이름(영문)", under two spellings, or next to duets: the entry most people sing wins.
func TestResolveArtistsPicksTheMainEntry(t *testing.T) {
	db := pkg.NewTestPG(t)
	for _, s := range []tsong{
		{name: "릴리릴리", artist: "위너(WINNER)", likes: 200000}, {name: "유닛곡", artist: "위너(WINNER)(민호&태현)", likes: 5000}, {name: "손님곡", artist: "위너(WINNER)(Feat.IU)", likes: 90000},
		{name: "I AM", artist: "IVE(아이브)", likes: 220000}, {name: "옛곡", artist: "IVE", likes: 3000},
		{name: "밤편지", artist: "IU", likes: 440000}, {name: "별 보러 갈래", artist: "아이유,박보검", likes: 9000},
		{name: "LOVE 119", artist: "RIIZE", likes: 90000}, {name: "SOLO", artist: "제니(JENNIE)", likes: 300000}, {name: "Mantra", artist: "제니", likes: 600000},
		{name: "낙하", artist: "AKMU(악뮤)", likes: 90000}, {name: "이불", artist: "NO:EL(장용준)", likes: 5000}, {name: "4 Walls", artist: "F(X)", likes: 80000}, {name: "가짜", artist: "F&F", likes: 10},
		{name: "영웅", artist: "NCT 127", likes: 140000}, {name: "Candy", artist: "NCT DREAM", likes: 180000}, {name: "BOSS", artist: "NCT U", likes: 90000},
	} {
		addSong(t, db, s)
	}
	nameless := addSong(t, db, tsong{name: "이름없음", artist: "빈가수", likes: 90000})
	mustExec(t, db, `insert into song_foreign_name (song_info_id, artist_en) values ($1, '')`, nameless)
	noel := addSong(t, db, tsong{name: "청혼", artist: "노을", likes: 90000})
	mustExec(t, db, `insert into song_foreign_name (song_info_id, artist_en) values ($1, 'Noel')`, noel)
	for in, want := range map[string][]string{
		"위너": {"위너(WINNER)"}, "winner": {"위너(WINNER)"}, "IVE": {"IVE(아이브)"}, "아이브": {"IVE(아이브)"}, "아이유": {"IU"},
		"제니": {"제니", "제니(JENNIE)"}, "f(x)": {"F(X)"}, "nct": {"NCT 127", "NCT DREAM", "NCT U"}, "엔시티": {"NCT 127", "NCT DREAM", "NCT U"},
		"nct dream": {"NCT DREAM"}, "악동뮤지션": {"AKMU(악뮤)"}, "NO:EL": {"NO:EL(장용준)"}, "noel": {"노을"}, "없는가수": nil, "": nil,
	} {
		if got := resolveArtists(context.Background(), db, []string{in}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", in, got, want)
		}
	}
}

// Foreign members ask "K-pop girl group songs"; K-POP is also an obscure singer in song_info.
func TestFallbackKpopIsNotASinger(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "젊음", artist: "K-POP", likes: 2000})
	addSong(t, db, tsong{name: "빨간 맛", artist: "레드벨벳", likes: 200000})
	v := Vocab{Countries: []string{"ENG", "JPN", "KOR"}}
	for _, text := range []string{"Upbeat K-pop girl group songs", "Bài K-pop sôi động của nhóm nữ", "เพลง K-pop สนุกๆ ของเกิร์ลกรุ๊ป", "欢快的K-pop女团歌曲", "輕快的K-pop女團歌曲", "Lagu K-pop girl group yang seru", "ノリのいいK-POPガールズグループの曲"} {
		q := ParseFallback(context.Background(), db, v, text)
		if len(q.Artists)+len(q.LikeArtists) > 0 || q.Gender != "female" || q.Country != "KOR" || !slices.Contains(q.Tags, "dance") {
			t.Errorf("%s: %+v", text, q)
		}
	}
	if q := ParseFallback(context.Background(), db, v, "kpop boy group"); q.Gender != "male" || len(q.Artists) > 0 {
		t.Errorf("boy group: %+v", q)
	}
	if q := ParseFallback(context.Background(), db, v, "레드벨벳 케이팝"); !slices.Equal(q.Artists, []string{"레드벨벳"}) {
		t.Errorf("a named singer stays: %+v", q)
	}
	if got := resolveArtists(context.Background(), db, []string{"K-pop", "레드벨벳"}); !slices.Equal(got, []string{"레드벨벳"}) {
		t.Errorf("gemini names: %v", got)
	}
}

func TestFallbackIdolGroups(t *testing.T) {
	for text, want := range map[string]string{"남자아이돌 타이틀곡": "male", "신나는 걸그룹 노래": "female", "여자 아이돌": "female", "보이그룹": "male",
		"걸그룹 말고 신나는 노래": "", "걸그룹 말고 보이그룹": "male"} {
		if q := ParseFallback(context.Background(), nil, Vocab{}, text); q.Gender != want {
			t.Errorf("%s: gender %q, want %q", text, q.Gender, want)
		}
	}
}

// The plain search drew "TOMBOY(R3HAB Remix)" for "K-pop girl group songs".
func TestRecommendLeavesOutRemixes(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "TOMBOY", artist: "아이들", genre: "댄스", likes: 20000})
	addSong(t, db, tsong{name: "TOMBOY(R3HAB Remix)", artist: "아이들", genre: "댄스", likes: 300000})
	addSong(t, db, tsong{name: "TT(TAK Remix)", artist: "트와이스", genre: "댄스", likes: 300000})
	res, err := recommendQuery(context.Background(), deps(db, nil), User{}, Query{Genres: []string{"댄스"}}, "fallback", nil)
	if err != nil || !slices.Equal(titlesOf(res), []string{"TOMBOY"}) {
		t.Errorf("got %v, %v", titlesOf(res), err)
	}
	res, err = recommendQuery(context.Background(), deps(db, nil), User{}, Query{Artists: []string{"트와이스"}}, "fallback", nil)
	if err != nil || len(res.Songs) != 1 { // all we have of a named singer
		t.Errorf("named singer: %v, %v", titlesOf(res), err)
	}
}

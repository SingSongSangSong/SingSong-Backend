package airec

import (
	"context"
	"reflect"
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
	for _, text := range []string{"박효신 동경과 비슷한", "박효신의 노래"} {
		if q := ParseFallback(context.Background(), db, testVocab, text); !reflect.DeepEqual(q.Artists, []string{"박효신"}) {
			t.Fatalf("%q: %+v", text, q)
		}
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

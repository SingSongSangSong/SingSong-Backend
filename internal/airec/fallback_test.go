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

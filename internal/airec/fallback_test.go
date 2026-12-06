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

package airec

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"
)

func geminiReply(w http.ResponseWriter, js string) {
	b, _ := json.Marshal(js)
	fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"text":%s}]}}]}`, b)
}

func TestParseWithGeminiDropsUnknownValues(t *testing.T) {
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		geminiReply(w, `{"genres":["발라드","없는장르"],"tags":["breakup","nope"],"gender":"male","difficulty":"medium"}`)
	})
	defer srv.Close()
	q, err := ParseWithGemini(context.Background(), g, testVocab, "x", false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(q.Genres, []string{"발라드"}) || !reflect.DeepEqual(q.Tags, []string{"breakup"}) || q.Gender != "male" || q.Difficulty != "" {
		t.Fatalf("%+v", q)
	}
}

func TestParseWithGeminiBadYearRange(t *testing.T) {
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { geminiReply(w, `{"year_from":2010,"year_to":2000}`) })
	defer srv.Close()
	q, _ := ParseWithGemini(context.Background(), g, testVocab, "x", false)
	if q.YearFrom != 0 || q.YearTo != 0 {
		t.Fatalf("%+v", q)
	}
}

func TestParseCachedFallsBackOn429(t *testing.T) {
	rdb := pkg.NewTestRedis(t)
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) })
	defer srv.Close()
	q, path := ParseCached(context.Background(), rdb, g, nil, testVocab, "쉬운 발라드", false)
	if path != "fallback" || q.Difficulty != "easy" {
		t.Fatalf("path=%s %+v", path, q)
	}
	if keys, _ := rdb.Keys(context.Background(), "airec:q4:*").Result(); len(keys) != 0 {
		t.Fatalf("cached: %v", keys)
	}
}

func TestParseCachedUsesCache(t *testing.T) {
	rdb := pkg.NewTestRedis(t)
	var n atomic.Int32
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		geminiReply(w, `{"genres":["발라드"]}`)
	})
	defer srv.Close()
	_, p1 := ParseCached(context.Background(), rdb, g, nil, testVocab, "발라드  추천", false)
	q, p2 := ParseCached(context.Background(), rdb, g, nil, testVocab, "발라드 추천 ", false)
	if p1 != "gemini" || p2 != "cache" || n.Load() != 1 || !reflect.DeepEqual(q.Genres, []string{"발라드"}) {
		t.Fatalf("%s %s %d %+v", p1, p2, n.Load(), q)
	}
}

func TestParseCachedSlowGemini(t *testing.T) {
	rdb := pkg.NewTestRedis(t)
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(parseTimeout + time.Second):
		case <-r.Context().Done():
		}
	})
	defer srv.Close()
	start := time.Now()
	_, path := ParseCached(context.Background(), rdb, g, nil, testVocab, "발라드", false)
	if path != "fallback" || time.Since(start) > parseTimeout+200*time.Millisecond {
		t.Fatalf("path=%s took %v", path, time.Since(start))
	}
}

func TestParseCachedNilGemini(t *testing.T) {
	_, path := ParseCached(context.Background(), nil, nil, nil, testVocab, "발라드", false)
	if path != "fallback" {
		t.Fatal(path)
	}
}

func TestNormalize(t *testing.T) {
	if got := Normalize("  쉬운   발라드 "); got != "쉬운 발라드" {
		t.Fatal(got)
	}
	if n := len([]rune(Normalize(strings.Repeat("가", 300)))); n != 255 {
		t.Fatal(n)
	}
}

func TestParseCachedResolvesGeminiArtists(t *testing.T) {
	db := pkg.NewTestPG(t)
	mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('s','Mr.Children',1)`)
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		geminiReply(w, `{"artists":["mr.children","전혀없는가수"]}`)
	})
	defer srv.Close()
	q, path := ParseCached(context.Background(), nil, g, db, testVocab, "미스터 칠드런", false)
	if path != "gemini" || !reflect.DeepEqual(q.Artists, []string{"Mr.Children"}) {
		t.Fatalf("path=%s %+v", path, q)
	}
}

func TestParseCachedLikeAndExcludeArtists(t *testing.T) {
	db := pkg.NewTestPG(t)
	mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('s','BIGBANG',1)`)
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		geminiReply(w, `{"artists":["bigbang"],"like_artists":["bigbang"],"exclude_artists":["bigbang"]}`)
	})
	defer srv.Close()
	q, _ := ParseCached(context.Background(), nil, g, db, testVocab, "빅뱅 좋아하는데 빅뱅은 아닌 비슷한 분위기", false)
	if len(q.Artists) != 0 || !reflect.DeepEqual(q.LikeArtists, []string{"BIGBANG"}) || !reflect.DeepEqual(q.ExcludeArtists, []string{"bigbang", "BIGBANG"}) {
		t.Fatalf("%+v", q)
	}
	if !q.HasConditions() {
		t.Fatal("like/exclude are conditions")
	}
}

// prod 2026-12-18: flash-lite put 빅뱅 only in like_artists for "빅뱅은 아닌", so 빅뱅 songs came back.
func TestParseCachedNegatedLikeArtistIsExcluded(t *testing.T) {
	db := pkg.NewTestPG(t)
	mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('거짓말','빅뱅',1), ('좋은 날','아이유',2)`)
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		geminiReply(w, `{"artists":["아이유"],"like_artists":["빅뱅"]}`)
	})
	defer srv.Close()
	q, _ := ParseCached(context.Background(), nil, g, db, testVocab, "빅뱅 좋아하는데 빅뱅은 아닌 비슷한 노래 아이유도", false)
	if !reflect.DeepEqual(q.ExcludeArtists, []string{"빅뱅"}) || !reflect.DeepEqual(q.LikeArtists, []string{"빅뱅"}) || !reflect.DeepEqual(q.Artists, []string{"아이유"}) {
		t.Fatalf("%+v", q)
	}
	// a singer named but not negated stays wanted, and a spelling absent from the sentence is never guessed as negated
	g2, srv2 := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		geminiReply(w, `{"artists":["IU"],"like_artists":["빅뱅"]}`)
	})
	defer srv2.Close()
	q, _ = ParseCached(context.Background(), nil, g2, db, testVocab, "아이유랑 빅뱅 같은 노래 발라드 말고", false)
	if len(q.ExcludeArtists) != 0 {
		t.Fatalf("%+v", q)
	}
}

func TestParseCachedKeyVersion(t *testing.T) {
	rdb := pkg.NewTestRedis(t)
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { geminiReply(w, `{"exclude_artists":["x"]}`) })
	defer srv.Close()
	ParseCached(context.Background(), rdb, g, nil, testVocab, "x 말고", false)
	if keys, _ := rdb.Keys(context.Background(), "airec:q4:*").Result(); len(keys) != 1 {
		t.Fatalf("keys=%v", keys)
	}
}

// prod files singers as "한글/English"; Gemini names one half.
func TestParseCachedResolvesSlashNames(t *testing.T) {
	db := pkg.NewTestPG(t)
	mustExec(t, db, `insert into song_info (song_name, artist_name, song_number) values ('거짓말','빅뱅/BIGBANG',1), ('좋은 날','아이유/IU',2)`)
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		geminiReply(w, `{"artists":["iu"],"like_artists":["빅뱅"],"exclude_artists":["빅뱅"]}`)
	})
	defer srv.Close()
	q, _ := ParseCached(context.Background(), nil, g, db, testVocab, "빅뱅 말고 비슷한 거랑 아이유", false)
	if !reflect.DeepEqual(q.LikeArtists, []string{"빅뱅/BIGBANG"}) || !reflect.DeepEqual(q.Artists, []string{"아이유/IU"}) {
		t.Fatalf("%+v", q)
	}
}

func TestCheckAgainstText(t *testing.T) {
	for _, c := range []struct {
		name, text string
		in, want   Query
	}{
		{"missed gender glued to a genre", "체념 연 비슷한 여자발리드",
			Query{Genres: []string{"발라드"}}, Query{Genres: []string{"발라드"}, Gender: "female"}},
		{"girl group name is not a gender", "여자친구랑 헤어진 남자가 부를 노래",
			Query{Tags: []string{"breakup"}}, Query{Tags: []string{"breakup"}, Gender: "male"}},
		{"stated gender is kept", "남자 발라드", Query{Gender: "female"}, Query{Gender: "female"}},
		{"invented years and vocal dropped", "체념 비슷한 노래",
			Query{YearFrom: 2000, YearTo: 2010, Vocal: "high"}, Query{}},
		{"stated era kept", "90년대 여자 가수 노래", Query{Gender: "female", YearFrom: 1990, YearTo: 1999}, Query{Gender: "female", YearFrom: 1990, YearTo: 1999}},
		{"옛날 keeps years", "신나는 옛날노래", Query{YearFrom: 1990, YearTo: 2005}, Query{YearFrom: 1990, YearTo: 2005}},
		{"지르는 keeps high", "빅뱅 노래중 완전 신나는 노래 지르는거", Query{Vocal: "high"}, Query{Vocal: "high"}},
		{"invented song dropped, named ones kept", "체념 연 베슷한 노래",
			Query{Songs: []SongRef{{"체념", "빅마마"}, {"친구라도 될 걸 그랬어", "거미"}, {"연", ""}}},
			Query{Songs: []SongRef{{"체념", "빅마마"}, {"연", ""}}}},
		{"song kept when only the artist is written", "빅뱅 러브송 같은 노래",
			Query{Songs: []SongRef{{"LOVE SONG", "빅뱅"}}}, Query{Songs: []SongRef{{"LOVE SONG", "빅뱅"}}}},
	} {
		q := c.in
		checkAgainstText(&q, Normalize(c.text))
		if !reflect.DeepEqual(q, c.want) {
			t.Errorf("%s: got %+v want %+v", c.name, q, c.want)
		}
	}
}

// The rules in checkAgainstText look for Korean words, so they say nothing about a question without Hangul.
func TestParseCachedForeignQuestion(t *testing.T) {
	db := pkg.NewTestPG(t)
	mustExec(t, db, `insert into song_info (song_name, artist_name, song_number, melon_likes) values ('봄날','방탄소년단',1,9), ('불타오르네','방탄소년단',2,1), ('x','BT''S',3,0)`)
	mustExec(t, db, `insert into song_foreign_name (song_info_id, name_en, artist_en) select song_info_id, case song_name when '봄날' then 'Spring Day' else '' end, 'BTS' from song_info where artist_name = '방탄소년단'`)
	mustExec(t, db, `with s as (insert into song_info (song_name, artist_name, song_number) values ('서면역에서','순순희',4) returning song_info_id) insert into song_foreign_name (song_info_id, artist_en) select song_info_id, 'SOONSOONHEE' from s`)
	var system string
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		system = string(b)
		geminiReply(w, `{"songs":[{"title":"봄날","artist":"방탄소년단"}],"artists":["BTS","Soonsoonhee"],"vocal":"high","year_from":2010,"year_to":2019}`)
	})
	defer srv.Close()
	q, path := ParseCached(context.Background(), nil, g, db, testVocab, "bài hát nốt cao của BTS thập niên này", true)
	if want := (Query{Songs: []SongRef{{"봄날", "방탄소년단"}}, Artists: []string{"방탄소년단", "순순희"}, Vocal: "high", YearFrom: 2010, YearTo: 2019}); path != "gemini" || !reflect.DeepEqual(q, want) {
		t.Fatalf("path=%s %+v", path, q)
	}
	if !strings.Contains(system, "Vietnamese") {
		t.Fatal("the model is not told that the request may be in another language")
	}
	// A Korean app user who types only "BTS" keeps the Korean rules: nothing in it says high notes or years.
	q, _ = ParseCached(context.Background(), nil, g, db, testVocab, "BTS", false)
	if strings.Contains(system, "Vietnamese") {
		t.Fatal("the prompt for Korean questions changed")
	}
	if q.Vocal != "" || q.YearFrom != 0 {
		t.Fatalf("made-up conditions kept: %+v", q)
	}
}

// The two apps read the same words differently, so neither may get the other's cached answer.
func TestParseCachedForeignCacheIsSeparate(t *testing.T) {
	rdb := pkg.NewTestRedis(t)
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { geminiReply(w, `{"vocal":"high"}`) })
	defer srv.Close()
	if q, _ := ParseCached(context.Background(), rdb, g, nil, testVocab, "BTS", true); q.Vocal != "high" {
		t.Fatalf("%+v", q)
	}
	if q, path := ParseCached(context.Background(), rdb, g, nil, testVocab, "BTS", false); path != "gemini" || q.Vocal != "" {
		t.Fatalf("path=%s %+v", path, q)
	}
}

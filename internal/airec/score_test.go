package airec

import (
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestScoreQueryBeatsPreference(t *testing.T) {
	q := Query{Vocal: "high"}
	hi := Candidate{Title: "hi", Tags: []string{"high"}, Sim: 0.5, SeedSim: -1, PersonalSim: -1, CondMatched: 1, CondTotal: 1}
	lo := Candidate{Title: "lo", Tags: []string{"low"}, Sim: 0.5, SeedSim: -1, PersonalSim: -1, CondMatched: 0, CondTotal: 1}
	s := ScoreAll(q, Pref{VocalRange: "low"}, []Candidate{lo, hi})
	if s[1].Score <= s[0].Score {
		t.Fatalf("high-tag song %v should beat low-tag song %v", s[1].Score, s[0].Score)
	}
}

func TestScoreNeutralForNewUser(t *testing.T) {
	cs := []Candidate{{Sim: -1, SeedSim: -1, PersonalSim: -1, MelonLikes: KnownMinLikes}, {Sim: -1, SeedSim: -1, PersonalSim: -1, MelonLikes: KnownMinLikes}}
	s := ScoreAll(Query{}, Pref{}, cs)
	if len(s) != len(cs) {
		t.Fatalf("len %d", len(s))
	}
	if math.Abs(s[0].Score-0.12) > 1e-9 { // 0.2 * neutral 0.5 + 0.1 * (0.2 * top Melon likes)
		t.Fatalf("score %v", s[0].Score)
	}
}

func TestScorePopularityOrdersEqualMatches(t *testing.T) {
	a := Candidate{Title: "a", Sim: 0.5, SeedSim: -1, PersonalSim: -1, TJ: 10}
	b := Candidate{Title: "b", Sim: 0.5, SeedSim: -1, PersonalSim: -1, TJ: 100}
	s := ScoreAll(Query{}, Pref{}, []Candidate{a, b})
	if s[1].Score <= s[0].Score {
		t.Fatalf("higher TJ should win: %v %v", s[0].Score, s[1].Score)
	}
}

func TestScorePopularQueryWeighting(t *testing.T) {
	a := Candidate{Title: "a", Sim: 1, SeedSim: -1, PersonalSim: -1}
	b := Candidate{Title: "b", Sim: 0.3, SeedSim: -1, PersonalSim: -1, TJ: 1, MelonLikes: 1, Actions: 1, GroupActions: 1}
	s := ScoreAll(Query{}, Pref{}, []Candidate{a, b})
	if s[0].Score <= s[1].Score {
		t.Fatalf("without popular, match should win: %v %v", s[0].Score, s[1].Score)
	}
	s = ScoreAll(Query{Popular: true}, Pref{}, []Candidate{a, b})
	if s[1].Score <= s[0].Score {
		t.Fatalf("with popular, popularity should win: %v %v", s[0].Score, s[1].Score)
	}
}

func scored(title, artist string, score float64) Scored {
	return Scored{Candidate: Candidate{Title: title, Artist: artist}, Score: score}
}

func TestSelectDiversity(t *testing.T) {
	in := []Scored{
		scored("가시", "버즈", 0.9), scored("가시 (MR)", "버즈", 0.89),
		scored("a", "x", 0.8), scored("b", "x", 0.7), scored("c", "x", 0.6), scored("d", "x", 0.5), scored("e", "x", 0.4),
	}
	out := Select(in, 20, nil, nil)
	perArtist, gasi := map[string]int{}, 0
	for _, s := range out {
		perArtist[s.Artist]++
		if s.Title == "가시" || s.Title == "가시 (MR)" {
			gasi++
		}
	}
	if perArtist["x"] != 3 || gasi != 1 || len(out) != 4 {
		t.Fatalf("x=%d gasi=%d len=%d", perArtist["x"], gasi, len(out))
	}
}

func TestSelectDeterministicWithSeed(t *testing.T) {
	var in []Scored
	for i := 0; i < 10; i++ {
		in = append(in, scored(string(rune('a'+i)), string(rune('A'+i)), 0.5+float64(i)*0.001))
	}
	titles := func(seed int64) []string {
		var r []string
		for _, s := range Select(in, 10, rand.New(rand.NewSource(seed)), nil) {
			r = append(r, s.Title)
		}
		return r
	}
	if !reflect.DeepEqual(titles(7), titles(7)) {
		t.Fatal("same seed must give same result")
	}
}

func TestSelectShufflesOnlyNearScores(t *testing.T) {
	in := []Scored{scored("top", "A", 0.9), scored("m1", "B", 0.5), scored("m2", "C", 0.5), scored("low", "D", 0.1)}
	for seed := int64(0); seed < 20; seed++ {
		out := Select(in, 4, rand.New(rand.NewSource(seed)), nil)
		if out[0].Title != "top" || out[3].Title != "low" {
			t.Fatalf("far scores must keep order: %v", out)
		}
	}
}

func TestReasonsOrderAndLimit(t *testing.T) {
	c := Candidate{Title: "x", Tags: []string{"high"}, Sim: 0.9, SeedSim: 0.8, PersonalSim: -1, SeedTitle: "동경",
		MelonLikes: 10, Actions: 5, GroupActions: 5, EasyReviews: 9, HardReviews: 1}
	s := ScoreAll(Query{Songs: []SongRef{{Title: "동경"}}}, Pref{}, []Candidate{c})
	want := []string{"동경과 비슷", "인기", "쉬움"}
	if !reflect.DeepEqual(s[0].Reasons, want) {
		t.Fatalf("reasons %v", s[0].Reasons)
	}
}

func TestReasonsLabels(t *testing.T) {
	c := Candidate{Genre: "발라드", Gender: "남성", Year: 2016, Tags: []string{"high", "breakup"}, Sim: 0.5, SeedSim: -1, PersonalSim: -1}
	q := Query{Gender: "male", Genres: []string{"발라드"}, Tags: []string{"breakup"}, YearFrom: 2014}
	got := ScoreAll(q, Pref{}, []Candidate{c})[0].Reasons
	want := []string{"고음", "남자 발라드", "이별"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reasons %v", got)
	}
	c.Tags = nil
	got = ScoreAll(Query{YearFrom: 2014}, Pref{}, []Candidate{c})[0].Reasons
	if !reflect.DeepEqual(got, []string{"2010년대"}) {
		t.Fatalf("reasons %v", got)
	}
}

func TestSeedParticle(t *testing.T) {
	if seedReason("동경") != "동경과 비슷" || seedReason("가시") != "가시와 비슷" || seedReason("Hello") != "Hello와 비슷" {
		t.Fatal(seedReason("동경"), seedReason("가시"), seedReason("Hello"))
	}
}

func TestSelectNamedArtistUncapped(t *testing.T) {
	var in []Scored
	for i := 0; i < 25; i++ {
		in = append(in, scored(fmt.Sprintf("t%d", i), "아이유", 1-float64(i)*0.01))
	}
	if n := len(Select(in, 20, nil, []string{"아이유"})); n != 20 {
		t.Fatalf("named artist capped: %d", n)
	}
	if n := len(Select(in, 20, nil, nil)); n != 3 {
		t.Fatalf("unnamed artist should cap at 3: %d", n)
	}
}

func TestReasonsAreHonest(t *testing.T) {
	// female, 2021 song returned for "남자 발라드 2000년대": no gender, genre or decade label may claim otherwise.
	c := Candidate{Genre: "댄스", Gender: "여성", Year: 2021, Sim: 0.5, SeedSim: -1, PersonalSim: -1}
	q := Query{Gender: "male", Genres: []string{"발라드"}, YearFrom: 2000, YearTo: 2009}
	if got := ScoreAll(q, Pref{}, []Candidate{c})[0].Reasons; len(got) != 0 {
		t.Fatalf("false labels %v", got)
	}
	c = Candidate{Genre: "발라드, 국내드라마", Gender: "남성", Year: 2004, Sim: 0.5, SeedSim: -1, PersonalSim: -1}
	got := ScoreAll(q, Pref{}, []Candidate{c})[0].Reasons
	if !reflect.DeepEqual(got, []string{"남자 발라드", "2000년대"}) {
		t.Fatalf("reasons %v", got)
	}
}

func TestCondCountsMRLiveAndCompoundGenre(t *testing.T) {
	m, n := condCounts(Query{WantMR: true, WantLive: true, Genres: []string{"발라드"}}, Candidate{IsMR: true, Genre: "록/메탈, 발라드"}, "")
	if m != 2 || n != 3 {
		t.Fatalf("matched %d of %d", m, n)
	}
}

func TestSelectMultiArtistSharesCap(t *testing.T) {
	var in []Scored
	for i := 0; i < 25; i++ {
		in = append(in, scored(fmt.Sprintf("a%d", i), "A", 1-float64(i)*0.01), scored(fmt.Sprintf("b%d", i), "B", 0.5-float64(i)*0.01))
	}
	out := Select(in, 20, nil, []string{"A", "B"})
	a := 0
	for _, s := range out {
		if s.Artist == "A" {
			a++
		}
	}
	if len(out) != 20 || a != 10 {
		t.Fatalf("n=%d A=%d", len(out), a)
	}
}

func TestSingGenderOK(t *testing.T) {
	for _, c := range []struct {
		want, artist string
		ok           bool
	}{
		{"male", "남성", true}, {"male", "혼성", true}, {"male", "여성", false}, {"male", "", false}, {"male", "알 수 없음", false},
		{"female", "여성", true}, {"female", "혼성", true}, {"female", "남성", false},
		{"any", "여성", true}, {"any", "", true}, {"", "남성", true}, {"", "", true},
	} {
		if got := SingGenderOK(c.want, c.artist); got != c.ok {
			t.Errorf("SingGenderOK(%q,%q)=%v", c.want, c.artist, got)
		}
	}
}

func TestEffectiveSingGender(t *testing.T) {
	assert := func(p Pref, token, want string) {
		t.Helper()
		if got := p.EffectiveSingGender(token); got != want {
			t.Errorf("%+v %q → %q, want %q", p, token, got, want)
		}
	}
	assert(Pref{}, "MALE", "male")
	assert(Pref{}, "FEMALE", "female")
	assert(Pref{}, "", "")
	assert(Pref{}, "Unknown", "")
	assert(Pref{SingGender: "female"}, "MALE", "female")
	assert(Pref{SingGender: "any"}, "MALE", "any")
}

func TestScoreSingGenderBonus(t *testing.T) {
	m := Candidate{Title: "a", Artist: "a", Gender: "남성", Sim: -1, SeedSim: -1, PersonalSim: -1}
	f := m
	f.Gender = "여성"
	s := ScoreAll(Query{}, Pref{SingGender: "male"}, []Candidate{m, f})
	if d := s[0].Score - s[1].Score; math.Abs(d-0.03) > 1e-9 {
		t.Fatalf("bonus=%v", d)
	}
	s = ScoreAll(Query{Gender: "female"}, Pref{SingGender: "male"}, []Candidate{m, f})
	if s[0].Score > s[1].Score {
		t.Fatalf("stated gender must win: %v %v", s[0].Score, s[1].Score)
	}
	s = ScoreAll(Query{}, Pref{SingGender: "any"}, []Candidate{m, f})
	if s[0].Score != s[1].Score {
		t.Fatalf("any must not boost")
	}
}

func TestExcludedMatchesNamePartsNotLetters(t *testing.T) {
	q := Query{ExcludeArtists: []string{"V", "빅뱅", "IU", "거미"}}
	for artist, want := range map[string]bool{
		"V": true, "빅뱅/BIGBANG": true, "G-DRAGON, 빅뱅": true, "아이유/IU": true, "거미": true,
		"Davichi": false, "SEVENTEEN": false, "거미줄밴드": false, "AKMU": false,
	} {
		if got := excluded(q, artist); got != want {
			t.Errorf("excluded(%q)=%v", artist, got)
		}
	}
}

func TestScoreUnknownBelowKnown(t *testing.T) {
	known := Candidate{Title: "a", Artist: "x", Sim: 0, SeedSim: -1, PersonalSim: -1, MelonLikes: 10000}
	unknown := Candidate{Title: "b", Artist: "y", Sim: 1, SeedSim: -1, PersonalSim: -1, MelonLikes: 9999, TJ: 100}
	s := ScoreAll(Query{}, Pref{}, []Candidate{known, unknown})
	assert.Greater(t, s[0].Score, s[1].Score) // a perfect match under the threshold still ranks below any known song
}

func TestScoreNamedArtistUnknownSmallPenalty(t *testing.T) {
	// a named artist's lesser-known song still beats filler from other artists, but not their own known songs
	c := Candidate{Title: "b", Artist: "y", Sim: 1, SeedSim: -1, PersonalSim: -1, MelonLikes: 0}
	plain := ScoreAll(Query{}, Pref{}, []Candidate{c})[0].Score
	named := ScoreAll(Query{Artists: []string{"y"}}, Pref{}, []Candidate{c})[0].Score
	assert.InDelta(t, 0.7, named-plain, 1e-9)
}

func TestScoreNamedArtistKnownSongsFirst(t *testing.T) {
	// "빅뱅 노래": 거짓말(known, little TJ) must beat a B-side with no Melon likes even when that one charts higher on TJ
	q := Query{Artists: []string{"빅뱅"}}
	hit := Candidate{Title: "거짓말", Artist: "빅뱅", Sim: 0.5, SeedSim: -1, PersonalSim: -1, MelonLikes: 50000, CondTotal: 1, CondMatched: 1}
	bside := Candidate{Title: "헤어지자", Artist: "빅뱅", Sim: 0.9, SeedSim: -1, PersonalSim: -1, MelonLikes: 0, TJ: 100, Actions: 10, CondTotal: 1, CondMatched: 1}
	s := ScoreAll(q, Pref{}, []Candidate{bside, hit})
	assert.Greater(t, s[1].Score, s[0].Score)
	assert.Greater(t, s[1].Score-s[0].Score, 0.05, "outside the Select shuffle band, so the known song always leads")
}

func TestScoreLowPopularityWeight(t *testing.T) {
	// default: popularity is only a tie-breaker (0.1); a 0.25 match gap beats full popularity
	a := Candidate{Title: "a", Sim: 0.75, SeedSim: -1, PersonalSim: -1, MelonLikes: 10000}
	b := Candidate{Title: "b", Sim: 0.5, SeedSim: -1, PersonalSim: -1, MelonLikes: 1e6, TJ: 1, Actions: 1, GroupActions: 1}
	s := ScoreAll(Query{}, Pref{}, []Candidate{a, b})
	assert.Greater(t, s[0].Score, s[1].Score)
}

func TestSelectShufflesWithinPointZeroFive(t *testing.T) {
	in := []Scored{scored("a", "1", 0.90), scored("b", "2", 0.86), scored("c", "3", 0.50)}
	firsts := map[string]bool{}
	for seed := int64(0); seed < 50; seed++ {
		out := Select(in, 3, rand.New(rand.NewSource(seed)), nil)
		firsts[out[0].Title] = true
		assert.Equal(t, "c", out[2].Title)
	}
	assert.True(t, firsts["a"] && firsts["b"], "0.04 apart must shuffle")
}

func TestForeignGenreOnlyWhenCountryMissing(t *testing.T) {
	assert.True(t, Foreign(Candidate{Genre: "POP, 록/메탈"}))
	assert.True(t, Foreign(Candidate{Genre: "J-POP"}))
	assert.False(t, Foreign(Candidate{Genre: "POP", Country: "KOR"})) // Korean versions of K-pop songs are filed as POP
	assert.False(t, Foreign(Candidate{Genre: "K-POP"}))
	assert.True(t, Foreign(Candidate{Country: "ENG"}))
}

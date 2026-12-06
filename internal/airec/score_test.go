package airec

import (
	"math"
	"math/rand"
	"reflect"
	"testing"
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
	cs := []Candidate{{Sim: -1, SeedSim: -1, PersonalSim: -1}, {Sim: -1, SeedSim: -1, PersonalSim: -1}}
	s := ScoreAll(Query{}, Pref{}, cs)
	if len(s) != len(cs) {
		t.Fatalf("len %d", len(s))
	}
	if math.Abs(s[0].Score-0.1) > 1e-9 { // 0.2 * neutral 0.5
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
	out := Select(in, 20, nil)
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
		for _, s := range Select(in, 10, rand.New(rand.NewSource(seed))) {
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
		out := Select(in, 4, rand.New(rand.NewSource(seed)))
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
	c := Candidate{Genre: "발라드", Tags: []string{"high", "breakup"}, Sim: 0.5, SeedSim: -1, PersonalSim: -1}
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

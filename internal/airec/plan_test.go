package airec

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var planVocab = Vocab{Genres: []string{"발라드", "댄스"}, Countries: []string{"KOR", "ENG", "JPN"}}

func parsePlan(t *testing.T, reply, text, lang string) Plan {
	t.Helper()
	g, stop := fakeGemini(reply, 0)
	defer stop()
	p, path, err := PlanCached(context.Background(), Deps{Gemini: g}, planVocab, text, lang, "")
	require.NoError(t, err)
	require.Equal(t, "plan", path)
	return p
}

func TestPlanDropsUnknownValues(t *testing.T) {
	p := parsePlan(t, `{"understood":" 신나는 노래 ","count":99,"genres":["댄스","없는장르"],"gender":"robot","tags":["dance","zzz"],
		"exclude_tags":["breakup","zzz"],"fame":"huge","my_songs":"everyone","titles":[{"title":"으르렁","artist":"EXO"},{"title":"제목만"}]}`, "신나는 노래", "")
	assert.Equal(t, "신나는 노래", p.Understood)
	assert.Equal(t, 20, p.Count)
	assert.Equal(t, []string{"댄스"}, p.Cond.Genres)
	assert.Equal(t, []string{"dance"}, p.Cond.Tags)
	assert.Empty(t, p.Cond.Gender)
	assert.Equal(t, []string{"breakup"}, p.ExcludeTags)
	assert.Empty(t, p.Fame)
	assert.Empty(t, p.Mine)
	assert.Equal(t, []SongRef{{"으르렁", "EXO"}}, p.Titles) // a title without its singer cannot be checked
}

func TestPlanCount(t *testing.T) {
	for reply, want := range map[string]int{`{}`: 20, `{"count":10}`: 10, `{"count":-3}`: 20, `{"count":0}`: 20, `{"count":1}`: 1} {
		assert.Equal(t, want, parsePlan(t, reply, "노래 10곡", "").Count, reply)
	}
}

func TestPlanCapsTitles(t *testing.T) {
	assert.Len(t, parsePlan(t, `{"titles":[`+strings.TrimSuffix(strings.Repeat(`{"title":"a","artist":"b"},`, 50), ",")+`]}`, "아이돌", "").Titles, maxTitles)
}

// "여자키" is about the key, not the singer.
func TestPlanKeyIsNotGender(t *testing.T) {
	for text, want := range map[string]string{"남자 발라드 여자키로 부르고 싶어": "male", "여자키로 부를 노래": "", "여자 노래 남자키로": "female", "여자 발라드": "female"} {
		assert.Equal(t, want, parsePlan(t, `{"gender":"female"}`, text, "").Cond.Gender, text)
	}
}

// Gemini's own reading of the singer stands unless it just mistook the key for the singer.
func TestPlanKeyWordKeepsStatedSinger(t *testing.T) {
	for _, c := range []struct{ text, gemini, want string }{
		{"보이그룹 노래 여자키로 부르고 싶어", "male", "male"}, {"남돌 노래 여자키로", "female", "male"},
		{"걸그룹 노래 여자키로", "female", "female"}, {"여자키로 부를 발라드", "female", ""},
	} {
		assert.Equal(t, c.want, parsePlan(t, `{"gender":"`+c.gemini+`"}`, c.text, "").Cond.Gender, c.text)
	}
}

func TestPlanWarmupHasNoVocalRange(t *testing.T) {
	assert.Empty(t, parsePlan(t, `{"vocal":"high"}`, "발성체크", "").Cond.Vocal)
}

// The Korean word rules must not touch a question in another language, and the reply language follows the app.
func TestPlanForeignKeepsConditionsAndNamesLanguage(t *testing.T) {
	var body atomic.Value
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body.Store(string(b))
		geminiReply(w, `{"gender":"female","vocal":"high"}`)
	})
	defer srv.Close()
	p, _, err := PlanCached(context.Background(), Deps{Gemini: g}, planVocab, "欢快的女团歌曲", "zh", "")
	require.NoError(t, err)
	assert.Equal(t, "female", p.Cond.Gender)
	assert.Equal(t, "high", p.Cond.Vocal)
	assert.Contains(t, body.Load(), "Chinese")
}

// A plan made from one person's taste is never served to another.
func TestPlanCacheIsPerTaste(t *testing.T) {
	rdb := pkg.NewTestRedis(t)
	var calls atomic.Int32
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		geminiReply(w, `{"count":3}`)
	})
	defer srv.Close()
	d := Deps{RDB: rdb, Gemini: g}
	paths := []string{}
	for _, taste := range []string{"아이유", "아이유", "빅뱅"} {
		p, path, err := PlanCached(context.Background(), d, planVocab, "노래", "", taste)
		require.NoError(t, err)
		assert.Equal(t, 3, p.Count)
		paths = append(paths, path)
	}
	assert.Equal(t, []string{"plan", "cache", "plan"}, paths)
	assert.EqualValues(t, 2, calls.Load())
	keys, err := rdb.Keys(context.Background(), "airec:p*").Result()
	require.NoError(t, err)
	assert.False(t, slices.ContainsFunc(keys, func(k string) bool { return strings.Contains(k, "아이유") }))
}

func TestPlanWithoutGeminiFails(t *testing.T) {
	_, _, err := PlanCached(context.Background(), Deps{}, planVocab, "노래", "", "")
	assert.Error(t, err)
}

// Gemini leaves out optional fields: on 2026-12-26 it answered 27 of 28 real questions with "understood" alone.
func TestPlanSchemaRequiresEveryField(t *testing.T) {
	var walk func(name string, s map[string]any)
	walk = func(name string, s map[string]any) {
		if items, ok := s["items"].(map[string]any); ok {
			walk(name+"[]", items)
		}
		props, _ := s["properties"].(map[string]any)
		required, _ := s["required"].([]string)
		order, _ := s["propertyOrdering"].([]string)
		for k, p := range props {
			if !slices.Contains(required, k) {
				t.Errorf("%s.%s is optional", name, k)
			}
			if !slices.Contains(order, k) {
				t.Errorf("%s.%s has no place in propertyOrdering", name, k)
			}
			walk(name+"."+k, p.(map[string]any))
		}
		if len(required) != len(props) || len(order) != len(props) {
			t.Errorf("%s: %d fields, %d required, %d ordered", name, len(props), len(required), len(order))
		}
	}
	walk("plan", planSchema)
	if order, _ := planSchema["propertyOrdering"].([]string); len(order) == 0 || order[0] != "understood" {
		t.Errorf("the AI must say what it understood before it fills in the rest: %v", order)
	}
}

// Few songs have difficulty reviews, so easy and hard must also steer the search by pitch.
func TestPlanDifficultyMeansPitch(t *testing.T) {
	assert.Equal(t, []string{"high"}, parsePlan(t, `{"difficulty":"hard"}`, "완전 어려운 노래", "").Cond.Tags)
	assert.Equal(t, []string{"high"}, parsePlan(t, `{"difficulty":"hard","tags":["high"]}`, "완전 어려운 노래", "").Cond.Tags)
	assert.Empty(t, parsePlan(t, `{"difficulty":"hard","exclude_tags":["high"]}`, "고음 없는 어려운 노래", "").Cond.Tags)
	assert.Equal(t, []string{"high"}, parsePlan(t, `{"difficulty":"easy"}`, "쉬운 노래", "").ExcludeTags)
	assert.Empty(t, parsePlan(t, `{"difficulty":"easy","tags":["high"]}`, "쉬운 고음 노래", "").ExcludeTags)
}

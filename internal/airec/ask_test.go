package airec

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// askGemini answers the plan call with plan and the check call with check(list of song lines), and records every request body.
type askGemini struct {
	plan   string
	check  func(songs []string) string
	delay  time.Duration // of the check call
	status int           // of the check call, 0 = 200
	hang   int           // how many first calls never answer
	mu     sync.Mutex
	bodies []string
}

func (a *askGemini) start(t *testing.T) *Gemini {
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(r.URL.Path, "embedContent") {
			json.NewEncoder(w).Encode(map[string]any{"embedding": map[string]any{"values": axisVec(5, 6, 0)}})
			return
		}
		a.mu.Lock()
		a.bodies = append(a.bodies, string(b))
		hang := len(a.bodies) <= a.hang
		a.mu.Unlock()
		if hang {
			<-r.Context().Done()
			return
		}
		if !strings.Contains(string(b), checkMark) {
			geminiReply(w, a.plan)
			return
		}
		select {
		case <-time.After(a.delay):
		case <-r.Context().Done():
			return
		}
		if a.status != 0 {
			w.WriteHeader(a.status)
			return
		}
		var req struct {
			Contents []struct{ Parts []struct{ Text string } }
		}
		_ = json.Unmarshal(b, &req)
		var lines []string
		for _, l := range strings.Split(req.Contents[0].Parts[0].Text, "\n") {
			var n int
			if c, _ := fmt.Sscanf(l, "%d. ", &n); c == 1 {
				lines = append(lines, l)
			}
		}
		geminiReply(w, a.check(lines))
	})
	t.Cleanup(srv.Close)
	return g
}

func ask(t *testing.T, db *sql.DB, a *askGemini, u User, text, lang string, share bool) Result {
	t.Helper()
	res, err := Ask(context.Background(), deps(db, a.start(t)), u, text, lang, share)
	require.NoError(t, err)
	return res
}

// logOf reads what llm_search_log.plan would keep.
func logOf(t *testing.T, res Result) planLog {
	t.Helper()
	var l planLog
	require.NoError(t, json.Unmarshal(res.Plan, &l))
	return l
}

func TestFailKind(t *testing.T) {
	for want, err := range map[string]error{
		"timeout": fmt.Errorf("gemini x: %w", context.DeadlineExceeded),
		"rate":    ErrRateLimited,
		"busy":    fmt.Errorf("gemini x: %w", errOverloaded),
		"other":   errors.New("broken"),
	} {
		assert.Equal(t, want, failKind(err))
	}
}

func numbers(songs []string) string {
	var p []string
	for i := range songs {
		p = append(p, strconv.Itoa(i+1))
	}
	return "[" + strings.Join(p, ",") + "]"
}

func pickAll(songs []string) string {
	return `{"reply":"신나는 곡 위주로 골랐어요","perfect":` + numbers(songs) + `,"good":[],"wrong":[]}`
}

func rejectAll(songs []string) string {
	return `{"reply":"x","perfect":[],"good":[],"wrong":` + numbers(songs) + `}`
}

func TestAskKeepsOnlyCheckedSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := range 10 {
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), genre: "발라드", likes: 20000 + i})
	}
	a := &askGemini{plan: `{"genres":["발라드"],"understood":"발라드"}`, check: func(songs []string) string {
		at := func(name string) int {
			for i, s := range songs {
				if strings.Contains(s, name+" ") {
					return i + 1
				}
			}
			return 0
		}
		var wrong []string
		for _, n := range []int{0, 3, 4, 5, 6, 7, 8} {
			wrong = append(wrong, strconv.Itoa(at(fmt.Sprintf("곡%d", n))))
		}
		// a repeated number and numbers that do not exist are ignored
		return fmt.Sprintf(`{"reply":"잔잔한 곡으로 골랐어요","good":[%d,%d],"perfect":[%d,%d,0,99],"wrong":[%s]}`,
			at("곡2"), at("곡9"), at("곡1"), at("곡1"), strings.Join(wrong, ","))
	}}
	res := ask(t, db, a, User{}, "발라드", "", false)
	assert.Equal(t, []string{"곡1", "곡9", "곡2"}, titlesOf(res)) // fit first, then Melon likes
	assert.Equal(t, "plan", res.Path)
	assert.Equal(t, "잔잔한 곡으로 골랐어요", res.Message)
	var log map[string]any
	require.NoError(t, json.Unmarshal(res.Plan, &log))
	assert.Equal(t, "발라드", log["understood"])
	assert.EqualValues(t, 10, log["candidates"])
	assert.EqualValues(t, 7, log["rejected"])
	assert.NotContains(t, log, "failed")
}

func TestAskCount(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 30, 20000)
	assert.Len(t, ask(t, db, &askGemini{plan: `{"count":10,"tags":["ballads"]}`, check: pickAll}, User{}, "10곡", "", false).Songs, 10)
	assert.Len(t, ask(t, db, &askGemini{plan: `{"tags":["ballads"]}`, check: pickAll}, User{}, "노래", "", false).Songs, 20)
}

func TestAskNothingFits(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 5, 20000)
	res := ask(t, db, &askGemini{plan: `{"tags":["ballads"]}`, check: rejectAll}, User{}, "노래", "", false)
	assert.Empty(t, res.Songs)
	assert.Equal(t, "검색 결과가 없습니다.", res.Message)
}

func TestAskCheckFailureShowsCandidates(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 25, 20000)
	why := map[string]string{"error": "busy", "broken": "other"}
	for name, a := range map[string]*askGemini{
		"error":  {status: 503},
		"broken": {check: func([]string) string { return `not json` }},
	} {
		a.plan = `{"tags":["ballads"]}`
		res := ask(t, db, a, User{}, "노래", "", false)
		assert.Len(t, res.Songs, 20, name)
		assert.Equal(t, "plan_unchecked", res.Path, name)
		assert.Empty(t, res.Message, name)
		assert.Equal(t, "error", logOf(t, res).Unchecked, name)
		assert.Equal(t, why[name], logOf(t, res).Failed, name)
	}
}

// The app gives up after 10 seconds.
func TestAskSlowCheckStillAnswers(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 25, 20000)
	defer func(d time.Duration) { checkTimeout = d }(checkTimeout)
	checkTimeout = 100 * time.Millisecond
	start := time.Now()
	res := ask(t, db, &askGemini{plan: `{"tags":["ballads"]}`, check: pickAll, delay: 5 * time.Second}, User{}, "노래", "", false)
	assert.Less(t, time.Since(start), 2*time.Second)
	assert.Equal(t, "plan_unchecked", res.Path)
	assert.Len(t, res.Songs, 20)
	assert.Equal(t, "timeout", logOf(t, res).Failed)
}

func TestAskPlanFailureFallsBack(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 25, 20000)
	res, err := Ask(context.Background(), deps(db, nil), User{}, "발라드", "", true)
	require.NoError(t, err)
	assert.Equal(t, "fallback", res.Path)
	assert.Len(t, res.Songs, 20)
	assert.Equal(t, "fallback", logOf(t, res).Source)
	assert.Equal(t, "other", logOf(t, res).Failed) // no Gemini key
	assert.Positive(t, res.Candidates)
	assert.Equal(t, res.Candidates, logOf(t, res).Candidates) // not 0: songs were found

	// the free tier's per-minute limit: the answer still comes, and the log says why it is a plain search
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTooManyRequests) })
	defer srv.Close()
	res, err = Ask(context.Background(), deps(db, g), User{}, "발라드", "", false)
	require.NoError(t, err)
	assert.Equal(t, "fallback", res.Path)
	assert.Len(t, res.Songs, 20)
	assert.Equal(t, "rate", logOf(t, res).Failed)
	assert.NotContains(t, string(res.Plan), "발라드") // never the sentence
}

func TestAskSingerOnlySkipsCheck(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := range 8 {
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: "데이식스", likes: 100})
	}
	likesPool(t, db, "남", 25, 90000)
	a := &askGemini{plan: `{"artists":["데이식스"]}`}
	res := ask(t, db, a, User{}, "데이식스", "", false)
	assert.Len(t, res.Songs, 8) // no filler by other singers
	assert.Len(t, a.bodies, 1)
	assert.Equal(t, "plan_unchecked", res.Path)
}

// Without sharing, nothing about the member may reach Gemini, even when the question is about their own list.
func TestAskWithoutSharingSendsNothingPersonal(t *testing.T) {
	db := pkg.NewTestPG(t)
	kept := addSong(t, db, tsong{name: "비밀곡", artist: "비밀가수", genre: "발라드", likes: 90000})
	likesPool(t, db, "남", 25, 90000)
	addEmb(t, db, kept, axisVec(1, 2, 0))
	addEmb(t, db, addSong(t, db, tsong{name: "닮은곡", artist: "나", likes: 90000}), axisVec(1, 2, 0.1))
	me := addMember(t, db, kept)
	for _, plan := range []string{`{"my_songs":"keep"}`, `{"my_songs":"similar"}`, `{"tags":["ballads"]}`, `{"new_to_me":true}`} {
		a := &askGemini{plan: plan, check: pickAll}
		res := ask(t, db, a, User{MemberID: me}, "내 보관함", "", false)
		assert.NotEmpty(t, res.Songs, plan)
		for i, b := range a.bodies {
			if i == 0 || strings.Contains(plan, "new_to_me") { // elsewhere the song may be an ordinary candidate, unmarked
				assert.NotContains(t, b, "비밀", plan)
			}
			assert.NotContains(t, b, "About this person", plan)
		}
		if strings.Contains(plan, "my_songs") {
			assert.Len(t, a.bodies, 1, plan)
		}
	}
	a := &askGemini{plan: `{"my_songs":"keep"}`, check: pickAll}
	res := ask(t, db, a, User{MemberID: me}, "내 보관함", "", false)
	assert.Equal(t, []string{"비밀곡"}, titlesOf(res))
	assert.Equal(t, "내 보관함에서 골랐어요.", res.Message)
}

func TestAskSharingTellsTaste(t *testing.T) {
	db := pkg.NewTestPG(t)
	kept := addSong(t, db, tsong{name: "아는곡", artist: "아는가수", genre: "발라드", likes: 90000})
	me := addMember(t, db, kept)
	mustExec(t, db, `update member set nickname = '별명비밀', email = 'secret@mail.com', birthyear = 1987, gender = 'FEMALE' where member_id = $1`, me)
	mustExec(t, db, `update keep_list set keep_name = '목록비밀' where member_id = $1`, me)
	mustExec(t, db, `insert into member_preference (member_id, vocal_range, tags) values ($1, 'low', '{breakup}')`, me)
	a := &askGemini{plan: `{"my_songs":"keep","tags":["ballads"]}`, check: pickAll}
	res := ask(t, db, a, User{MemberID: me, Gender: "FEMALE", BirthYear: 1987}, "내 보관함 발라드", "", true)
	require.Len(t, a.bodies, 2)
	assert.Equal(t, "plan", res.Path)
	assert.Contains(t, a.bodies[0], "아는가수")
	assert.Contains(t, a.bodies[0], "low")
	for _, b := range a.bodies {
		for _, secret := range []string{"별명비밀", "secret@mail", "목록비밀", "1987", "FEMALE", fmt.Sprintf("member_id")} {
			assert.NotContains(t, b, secret)
		}
	}
	assert.NotContains(t, string(res.Plan), "아는곡")
}

func TestAskSaysWhenOwnListIsEmpty(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "남", 25, 90000)
	for lang, want := range map[string]string{"": "아직 담은 곡이 없어서 다른 노래로 골랐어요.", "en": mineLine["en"].emptyKeep} {
		a := &askGemini{plan: `{"my_songs":"keep","tags":["ballads"]}`, check: pickAll}
		res := ask(t, db, a, User{MemberID: addMember(t, db)}, "내 보관함", lang, false)
		assert.Len(t, res.Songs, 20)
		assert.Equal(t, want, res.Message)
		assert.Len(t, a.bodies, 2) // the replacement songs are not personal, so they are checked
	}
}

func TestMineLinesInEveryLanguage(t *testing.T) {
	for lang := range langName {
		l := mineLine[lang]
		for _, s := range []string{l.usedKeep, l.usedSung, l.similar, l.emptyKeep, l.emptySung, l.noMatch} {
			assert.NotEmpty(t, s, lang)
		}
	}
}

func TestCleanReply(t *testing.T) {
	long := strings.Repeat("가", 61)
	for in, want := range map[string]string{
		"'봄날' 같은 잔잔한 곡이에요": "",
		" 신나는 곡 위주로 골랐어요 ": "신나는 곡 위주로 골랐어요", "https://a.b 보세요": "", "www.a.b": "", "번호는 82072예요": "", `"봄날" 추천`: "", "‘봄날’ 추천": "", long: "", "1990년대 곡이에요": "1990년대 곡이에요",
		"두 줄\n이에요": "두 줄 이에요",
	} {
		assert.Equal(t, want, cleanReply(in, ""), in)
	}
	assert.Equal(t, "Songs you'll know by heart, and easy to sing along to with friends", cleanReply("Songs you'll know by heart, and easy to sing along to with friends", "en"))
}

func TestAskSpreadsNamedSingers(t *testing.T) {
	db := pkg.NewTestPG(t)
	for a := range 5 {
		for i := range 10 {
			addSong(t, db, tsong{name: fmt.Sprintf("곡%d-%d", a, i), artist: fmt.Sprintf("팀%d", a), likes: 100 + a*100000})
		}
	}
	res := ask(t, db, &askGemini{plan: `{"count":10,"artists":["팀0","팀1","팀2","팀3","팀4"]}`}, User{}, "팀 노래 10곡", "", false)
	per := map[string]int{}
	for _, s := range res.Songs {
		per[s.Artist]++
	}
	assert.Equal(t, map[string]int{"팀0": 2, "팀1": 2, "팀2": 2, "팀3": 2, "팀4": 2}, per)
}

// None of the member's songs passes the check: other songs are picked, and the answer says so.
func TestAskOwnSongsAllRejected(t *testing.T) {
	db := pkg.NewTestPG(t)
	kept := addSong(t, db, tsong{name: "내발라드", artist: "가", genre: "발라드", likes: 90000})
	likesPool(t, db, "남", 25, 90000)
	a := &askGemini{plan: `{"my_songs":"keep","tags":["dance"]}`}
	a.check = func(songs []string) string {
		if len(songs) == 1 {
			return `{"perfect":[],"good":[],"wrong":[],"reply":"없어요"}` // unlisted is not picked: their own songs are never filled up
		}
		return pickAll(songs)
	}
	res := ask(t, db, a, User{MemberID: addMember(t, db, kept)}, "내 보관함에서 신나는 노래", "", true)
	assert.Len(t, res.Songs, 20)
	assert.NotContains(t, titlesOf(res), "내발라드")
	assert.Equal(t, mineLine[""].noMatch, res.Message)
}

// Without sharing the AI cannot judge the member's songs, so the server keeps only those with the asked mood.
func TestAskOwnSongsKeepMoodWithoutSharing(t *testing.T) {
	db := pkg.NewTestPG(t)
	ids := []int64{addSong(t, db, tsong{name: "신나는곡", artist: "가", likes: 10, tags: []string{"dance"}})}
	for i := range 5 {
		ids = append(ids, addSong(t, db, tsong{name: fmt.Sprintf("잔잔한곡%d", i), artist: "나", likes: 90000, tags: []string{"ballads"}}))
	}
	a := &askGemini{plan: `{"my_songs":"keep","tags":["dance"]}`, check: pickAll}
	me := addMember(t, db, ids...)
	assert.Equal(t, []string{"신나는곡"}, titlesOf(ask(t, db, a, User{MemberID: me}, "내 보관함에서 신나는 노래", "", false)))

	likesPool(t, db, "남", 25, 90000)
	a = &askGemini{plan: `{"my_songs":"keep","tags":["breakup"]}`, check: pickAll}
	res := ask(t, db, a, User{MemberID: me}, "내 보관함에서 이별 노래", "", false)
	assert.Len(t, res.Songs, 20)
	assert.Equal(t, mineLine[""].noMatch, res.Message)
}

// Valid JSON that does not hold an answer is a failed check, not "nothing fits".
func TestAskIncompleteCheckShowsCandidates(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 25, 20000)
	for _, reply := range []string{`{"reply":"x"}`, `{}`, `null`, `{"perfect":[99],"good":[],"wrong":[]}`} {
		res := ask(t, db, &askGemini{plan: `{"tags":["ballads"]}`, check: func([]string) string { return reply }}, User{}, "노래", "", false)
		assert.Len(t, res.Songs, 20, reply)
		assert.Equal(t, "plan_unchecked", res.Path, reply)
	}
}

func TestAskNoTimeLeftSkipsCheck(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 25, 20000)
	defer func(d time.Duration) { askBudget = d }(askBudget)
	askBudget = 500 * time.Millisecond
	a := &askGemini{plan: `{"tags":["ballads"]}`, check: pickAll}
	res := ask(t, db, a, User{}, "노래", "", false)
	assert.Len(t, res.Songs, 20)
	assert.Len(t, a.bodies, 1)
	assert.Equal(t, "timeout", logOf(t, res).Failed)
}

// "아이유 숨은 명곡" is more than a singer: it is checked, and her lesser-known songs come first.
func TestAskHiddenSongsOfSinger(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := range 25 {
		addSong(t, db, tsong{name: fmt.Sprintf("히트%d", i), artist: "아이유", likes: 300000})
		addSong(t, db, tsong{name: fmt.Sprintf("숨은%d", i), artist: "아이유", likes: 5000})
	}
	a := &askGemini{plan: `{"artists":["아이유"],"fame":"hidden"}`, check: pickAll}
	for _, s := range titlesOf(ask(t, db, a, User{}, "아이유 숨은 명곡", "", false)) {
		assert.Contains(t, s, "숨은")
	}
	assert.Len(t, a.bodies, 2)
}

// A typed title comes first whatever the likes of the songs the AI adds, and is checked like any other question.
func TestAskTypedTitleComesFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "붉은노을", artist: "빅뱅", likes: 30000})
	var titles []string
	for i := range 10 {
		addSong(t, db, tsong{name: fmt.Sprintf("큰곡%d", i), artist: fmt.Sprintf("가수%d", i), likes: 300000})
		titles = append(titles, fmt.Sprintf(`{"title":"큰곡%d","artist":"가수%d"}`, i, i))
	}
	a := &askGemini{plan: `{"songs":[{"title":"붉은노을"}],"titles":[` + strings.Join(titles, ",") + `]}`, check: pickAll}
	res := ask(t, db, a, User{}, "붉은노을", "", false)
	assert.Equal(t, "붉은노을", titlesOf(res)[0])
	assert.Len(t, res.Songs, 11)

	a = &askGemini{plan: `{"songs":[{"title":"없는제목"}]}`, check: func([]string) string { return `{"perfect":[],"good":[],"wrong":[],"reply":""}` }}
	assert.Empty(t, ask(t, db, a, User{}, "없는제목", "", false).Songs) // not 20 unrelated songs
}

// "인기 노래" means what is on the chart now, not songs with the most Melon likes.
func TestAskPopularUsesChart(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "옛", 60, 300000)
	for i := range 20 {
		addSong(t, db, tsong{name: fmt.Sprintf("차트%d", i), artist: fmt.Sprintf("차트가수%d", i), likes: 8000, tj: float64(100 - i)})
	}
	res := ask(t, db, &askGemini{plan: `{"popular":true}`, check: pickAll}, User{}, "인기 노래", "", false)
	for _, s := range titlesOf(res) {
		assert.Contains(t, s, "차트")
	}
	assert.Equal(t, "차트0", titlesOf(res)[0])
}

// "내 보관함에서 10곡" and "새로운 노래" say nothing the AI could judge a song by; a check would only throw songs away.
func TestAskNothingToJudgeSkipsCheck(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 30, 20000)
	var ids []int64
	for i := range 12 {
		ids = append(ids, addSong(t, db, tsong{name: fmt.Sprintf("내곡%d", i), artist: fmt.Sprintf("나%d", i), likes: 100}))
	}
	me := User{MemberID: addMember(t, db, ids...)}
	res := ask(t, db, &askGemini{plan: `{"my_songs":"keep","count":10}`, check: rejectAll}, me, "내 보관함에서 10곡", "", true)
	assert.Len(t, res.Songs, 10)
	assert.Equal(t, "내 보관함에서 골랐어요.", res.Message)
	res = ask(t, db, &askGemini{plan: `{"new_to_me":true}`, check: rejectAll}, User{}, "새로운 노래", "", false)
	assert.Len(t, res.Songs, 20)
}

// The check used to leave 2 of 40 songs for "발성체크": songs it did not call wrong now fill the answer up to ten.
func TestAskTopsUpShortAnswers(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 25, 20000)
	var first, bad string
	check := func(songs []string) string {
		title := func(i int) string { return strings.Fields(songs[i])[1] }
		first, bad = title(4), title(0)
		return `{"perfect":[5],"good":[],"wrong":[1],"reply":"x"}`
	}
	got := titlesOf(ask(t, db, &askGemini{plan: `{"tags":["ballads"]}`, check: check}, User{}, "발성체크", "", false))
	require.Len(t, got, 10)
	assert.Equal(t, first, got[0])
	assert.NotContains(t, got, bad)
	assert.Len(t, ask(t, db, &askGemini{plan: `{"count":3,"tags":["ballads"]}`, check: check}, User{}, "3곡", "", false).Songs, 3)
}

// Gemini's free tier often leaves one call hanging while the next one answers at once.
func TestAskAsksAgainWhenGeminiHangs(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "곡", 25, 20000)
	defer func(d time.Duration) { hedgeAfter = d }(hedgeAfter)
	hedgeAfter = 100 * time.Millisecond
	a := &askGemini{plan: `{"tags":["ballads"]}`, check: pickAll, hang: 1}
	start := time.Now()
	res := ask(t, db, a, User{}, "노래", "", false)
	assert.Equal(t, "plan", res.Path)
	assert.Less(t, time.Since(start), 2*time.Second)
}

func TestHedgedReturnsAnErrorAtOnce(t *testing.T) {
	calls := 0
	start := time.Now()
	_, err := hedged(context.Background(), func(context.Context) ([]byte, error) { calls++; return nil, ErrRateLimited })
	assert.ErrorIs(t, err, ErrRateLimited)
	assert.Equal(t, 1, calls)
	assert.Less(t, time.Since(start), hedgeAfter)
}

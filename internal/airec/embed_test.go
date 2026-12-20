package airec

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// embedGemini answers every embed request with one unit vector per request item; call n (1-based) gets status fail[n] instead.
func embedGemini(fail map[int32]int) (*Gemini, *atomic.Int32, func()) {
	var calls atomic.Int32
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		if code, ok := fail[calls.Add(1)]; ok {
			w.WriteHeader(code)
			return
		}
		var body struct{ Requests []any }
		json.NewDecoder(r.Body).Decode(&body)
		if !strings.Contains(r.URL.Path, "batchEmbedContents") {
			json.NewEncoder(w).Encode(map[string]any{"embedding": map[string]any{"values": axisVec(1, 2, 0)}})
			return
		}
		out := make([]any, len(body.Requests))
		for i := range out {
			out[i] = map[string]any{"values": axisVec(1, 2, 0)}
		}
		json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
	})
	return g, &calls, srv.Close
}

func countEmb(t *testing.T, db *sql.DB) (n int) {
	t.Helper()
	if err := db.QueryRow(`select count(*) from song_embedding`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return
}

func TestSongTextHasNoLyricsAndKoreanTags(t *testing.T) {
	db := pkg.NewTestPG(t)
	var id int64
	if err := db.QueryRow(`insert into song_info (song_name, artist_name, genre, song_number, breakup, ballads, lyrics_summary, year)
		values ('노래','가수','발라드',7001,true,true,'이별 노래',2011) returning song_info_id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into raw_song_info (song_number, song_name, artist_name, lyrics, song_info_id) values (7001,'노래','가수','절대나오면안되는가사원문',$1)`, id); err != nil {
		t.Fatal(err)
	}
	jobs, err := pendingSongs(context.Background(), db)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs=%d err=%v", len(jobs), err)
	}
	txt := jobs[0].text
	if !strings.Contains(txt, "상황: 이별, 발라드") || !strings.Contains(txt, "제목: 노래") || !strings.Contains(txt, "발매: 2011년") || !strings.Contains(txt, "가사 요약: 이별 노래") {
		t.Fatalf("text=%q", txt)
	}
	if strings.Contains(txt, "가사원문") || strings.Contains(txt, "장르: \n") {
		t.Fatalf("text=%q", txt)
	}
}

func TestRunEmbedOnlyChanged(t *testing.T) {
	embedPause = 0
	db := pkg.NewTestPG(t)
	addMany(t, db, 3, "발라드", "남성")
	g, calls, stop := embedGemini(nil)
	defer stop()
	n, err := RunEmbed(context.Background(), db, g, 10)
	if err != nil || n != 3 || countEmb(t, db) != 3 || calls.Load() != 1 {
		t.Fatalf("n=%d err=%v calls=%d", n, err, calls.Load())
	}
	n, err = RunEmbed(context.Background(), db, g, 10)
	if err != nil || n != 0 || calls.Load() != 1 {
		t.Fatalf("unchanged: n=%d err=%v calls=%d", n, err, calls.Load())
	}
	if _, err := db.Exec(`update song_info set genre='댄스' where song_name='발라드곡2'`); err != nil {
		t.Fatal(err)
	}
	n, err = RunEmbed(context.Background(), db, g, 10)
	if err != nil || n != 1 || calls.Load() != 2 {
		t.Fatalf("changed: n=%d err=%v calls=%d", n, err, calls.Load())
	}
	var h string
	if err := db.QueryRow(`select text_hash from song_embedding e join song_info s using (song_info_id) where s.song_name='발라드곡2'`).Scan(&h); err != nil || len(h) != 40 {
		t.Fatalf("hash=%q err=%v", h, err)
	}
}

func TestRunEmbedBudget(t *testing.T) {
	embedPause = 0
	db := pkg.NewTestPG(t)
	addMany(t, db, 250, "발라드", "남성")
	g, calls, stop := embedGemini(nil)
	defer stop()
	n, err := RunEmbed(context.Background(), db, g, 2)
	if err != nil || n != 200 || calls.Load() != 2 || countEmb(t, db) != 200 {
		t.Fatalf("n=%d err=%v calls=%d", n, err, calls.Load())
	}
}

func TestRunEmbedStopsOn429(t *testing.T) {
	embedPause = 0
	db := pkg.NewTestPG(t)
	addMany(t, db, 250, "발라드", "남성")
	g, calls, stop := embedGemini(map[int32]int{2: http.StatusTooManyRequests})
	defer stop()
	n, err := RunEmbed(context.Background(), db, g, 10)
	if err != nil || n != 100 || calls.Load() != 2 || countEmb(t, db) != 100 {
		t.Fatalf("n=%d err=%v calls=%d", n, err, calls.Load())
	}
}

func TestRunEmbedRetriesOneFailedRequest(t *testing.T) {
	embedPause = 0
	db := pkg.NewTestPG(t)
	addMany(t, db, 250, "발라드", "남성")
	g, calls, stop := embedGemini(map[int32]int{2: http.StatusInternalServerError, 4: http.StatusInternalServerError})
	defer stop()
	n, err := RunEmbed(context.Background(), db, g, 10)
	if err != nil || n != 250 || calls.Load() != 5 || countEmb(t, db) != 250 {
		t.Fatalf("n=%d err=%v calls=%d", n, err, calls.Load())
	}
}

func TestRunEmbedFailsWhenRetryFails(t *testing.T) {
	embedPause = 0
	db := pkg.NewTestPG(t)
	addMany(t, db, 250, "발라드", "남성")
	g, calls, stop := embedGemini(map[int32]int{2: http.StatusInternalServerError, 3: http.StatusInternalServerError})
	defer stop()
	n, err := RunEmbed(context.Background(), db, g, 10)
	if err == nil || n != 100 || calls.Load() != 3 || countEmb(t, db) != 100 {
		t.Fatalf("n=%d err=%v calls=%d", n, err, calls.Load())
	}
}

func TestRunEmbedNoKey(t *testing.T) {
	db := pkg.NewTestPG(t)
	addMany(t, db, 2, "발라드", "남성")
	n, err := RunEmbed(context.Background(), db, nil, 10)
	if n != 0 || err != nil || countEmb(t, db) != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestEmbedPauseFromEnv(t *testing.T) {
	defer func(d time.Duration) { embedPause = d }(embedPause)
	for in, want := range map[string]time.Duration{"": time.Minute, "abc": time.Minute, "-5s": time.Minute, "7s": 7 * time.Second, "30": 30 * time.Second} {
		if got := ConfigureEmbedPause(in); got != want || embedPause != want {
			t.Fatalf("%q: %v", in, got)
		}
	}
}

// 무료 한도가 하루 1,000곡이라 노래방에서 실제로 찾는 인기곡부터 만든다(TJ 점수+인기도, 같으면 멜론 좋아요).
func TestPendingSongsPopularFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	for _, s := range []string{
		`('무명곡',  '가수', 8001, null, 0,  null)`,
		`('좋아요곡', '가수', 8002, null, 0,  500)`,
		`('인기도곡', '가수', 8003, null, 10, null)`,
		`('차트곡',  '가수', 8004, 30,   0,  null)`,
	} {
		if _, err := db.Exec(`insert into song_info (song_name, artist_name, song_number, tj_score, popularity, melon_likes) values ` + s); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := pendingSongs(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, j := range jobs {
		got = append(got, strings.SplitN(strings.TrimPrefix(j.text, "제목: "), "\n", 2)[0])
	}
	if want := "차트곡 인기도곡 좋아요곡 무명곡"; strings.Join(got, " ") != want {
		t.Fatalf("order=%v want %s", got, want)
	}
}

func TestPendingSongsKnownFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	hot := addSong(t, db, tsong{name: "인기", artist: "a", tj: 100})
	known := addSong(t, db, tsong{name: "아는곡", artist: "b", tj: 1, likes: 10000})
	jobs, err := pendingSongs(context.Background(), db)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	assert.Equal(t, []int64{known, hot}, []int64{jobs[0].id, jobs[1].id})
}

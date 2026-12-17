// Package game: 플레이그라운드 게임(오늘의 퀴즈, 노래 월드컵).
package game

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"SingSong-Server/internal/airec"
)

const (
	QuestionCount = 5
	LimitMS       = 5000
	GraceMS       = 2000
)

var ErrNoQuiz = errors.New("not enough songs for a quiz")

// 서버 컨테이너에 tzdata가 없을 수 있어 LoadLocation 대신 고정 오프셋.
var kst = time.FixedZone("KST", 9*3600)

// KSTDate: 한국 날짜 "2006-01-02".
func KSTDate(t time.Time) string { return t.In(kst).Format("2006-01-02") }

type Question struct {
	Kind        string   `json:"kind"` // cover | year | desc
	SongID      int64    `json:"songId"`
	Title       string   `json:"title"`
	Artist      string   `json:"artist"`
	Album       string   `json:"album"`
	Description string   `json:"description,omitempty"`
	Options     []string `json:"options"`
	Answer      int      `json:"answer"`
}

type song struct {
	id                          int64
	title, artist, album, genre string
	year                        int
	desc                        string
	key                         string
}

func (s song) label() string { return s.title + " - " + s.artist }

// EnsureQuiz: 그날 문제를 돌려준다. 없으면 만들어 저장하고, 동시 요청은 먼저 저장된 줄을 다시 읽어 같은 문제를 받는다.
func EnsureQuiz(ctx context.Context, db *sql.DB, date string, rnd *rand.Rand) ([]Question, error) {
	if qs, err := readQuiz(ctx, db, date); err != nil || qs != nil {
		return qs, err
	}
	day, err := time.Parse("2006-01-02", date)
	if err != nil {
		return nil, err
	}
	excluded, err := recentKeys(ctx, db, date)
	if err != nil {
		return nil, err
	}
	var qs []Question
	for _, limit := range []int{3000, 6000, 0} {
		pool, err := readPool(ctx, db, limit)
		if err != nil {
			return nil, err
		}
		if qs = buildQuestions(pool, excluded, day.Year(), rnd); qs != nil {
			break
		}
	}
	if qs == nil {
		return nil, ErrNoQuiz
	}
	b, err := json.Marshal(qs)
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `insert into quiz_day (quiz_date, questions) values ($1, $2) on conflict (quiz_date) do nothing`, date, b); err != nil {
		return nil, err
	}
	return readQuiz(ctx, db, date)
}

func readQuiz(ctx context.Context, db *sql.DB, date string) ([]Question, error) {
	var b []byte
	err := db.QueryRowContext(ctx, `select questions from quiz_day where quiz_date = $1`, date).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var qs []Question
	if err := json.Unmarshal(b, &qs); err != nil {
		return nil, err
	}
	return qs, nil
}

// recentKeys: 최근 30일 문제 곡의 노래 키.
func recentKeys(ctx context.Context, db *sql.DB, date string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `select questions from quiz_day where quiz_date >= $1::date - 30 and quiz_date < $1::date`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		var qs []Question
		if err := json.Unmarshal(b, &qs); err != nil {
			return nil, err
		}
		for _, q := range qs {
			ids = append(ids, q.SongID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	if len(ids) == 0 {
		return keys, nil
	}
	r2, err := db.QueryContext(ctx, `select song_name, artist_name from song_info where song_info_id = any($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer r2.Close()
	for r2.Next() {
		var t, a string
		if err := r2.Scan(&t, &a); err != nil {
			return nil, err
		}
		keys[airec.DedupeKey(t, a)] = true
	}
	return keys, r2.Err()
}

// readPool: 문제 곡 후보 상위 limit줄(0이면 전체), 같은 노래는 첫 줄만.
func readPool(ctx context.Context, db *sql.DB, limit int) ([]song, error) {
	q := `select song_info_id, song_name, artist_name, album, coalesce(genre,''), year, lyrics_summary from song_info
		where deleted_at is null and album like 'http%' and year is not null and lyrics_summary <> ''
		order by (coalesce(is_mr,false) or coalesce(is_live,false)), melon_likes desc nulls last, song_info_id`
	args := []any{}
	if limit > 0 {
		q += ` limit $1`
		args = append(args, limit)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var pool []song
	for rows.Next() {
		var s song
		if err := rows.Scan(&s.id, &s.title, &s.artist, &s.album, &s.genre, &s.year, &s.desc); err != nil {
			return nil, err
		}
		s.key = airec.DedupeKey(s.title, s.artist)
		if !seen[s.key] {
			seen[s.key] = true
			pool = append(pool, s)
		}
	}
	return pool, rows.Err()
}

// buildQuestions: 못 채우면 nil.
func buildQuestions(pool []song, excluded map[string]bool, thisYear int, rnd *rand.Rand) []Question {
	var cands []song
	for _, i := range rnd.Perm(len(pool)) {
		if !excluded[pool[i].key] {
			cands = append(cands, pool[i])
		}
	}
	descAt := -1
	for i, s := range cands {
		if !descLeaks(s.desc, s.title, s.artist) {
			descAt = i
			break
		}
	}
	if len(cands) < QuestionCount || len(pool) < 4 || descAt < 0 {
		return nil
	}
	kinds := []string{"cover", "cover", "year", "year"}
	rnd.Shuffle(len(kinds), func(i, j int) { kinds[i], kinds[j] = kinds[j], kinds[i] })
	kinds = append(kinds, "desc")
	rnd.Shuffle(len(kinds), func(i, j int) { kinds[i], kinds[j] = kinds[j], kinds[i] })

	// desc 곡(picks[0])은 desc 자리에, 나머지는 순서대로. 연도 문제는 올해 이하 곡만.
	descSong := cands[descAt]
	rest := slices.Delete(slices.Clone(cands), descAt, descAt+1)
	qs := make([]Question, 0, QuestionCount)
	for _, k := range kinds {
		var s song
		if k == "desc" {
			s = descSong
		} else {
			at := slices.IndexFunc(rest, func(c song) bool { return k != "year" || c.year <= thisYear })
			if at < 0 {
				return nil
			}
			s = rest[at]
			rest = slices.Delete(slices.Clone(rest), at, at+1)
		}
		q := Question{Kind: k, SongID: s.id, Title: s.title, Artist: s.artist, Album: s.album}
		if k == "year" {
			opts := yearOptions(s.year, thisYear, rnd)
			if opts == nil {
				return nil
			}
			q.Options = opts
		} else {
			if k == "desc" {
				q.Description = firstSentences(s.desc, 2)
			}
			q.Options = songOptions(s, pool, rnd)
		}
		answer := s.label()
		if k == "year" {
			answer = strconv.Itoa(s.year)
		}
		rnd.Shuffle(len(q.Options), func(i, j int) { q.Options[i], q.Options[j] = q.Options[j], q.Options[i] })
		for i, o := range q.Options {
			if o == answer {
				q.Answer = i
			}
		}
		qs = append(qs, q)
	}
	return qs
}

// songOptions: 정답 + 오답 3개(같은 가수 → 비슷한 장르·연도 → 아무 곡 순). 풀의 키가 모두 달라 같은 노래가 두 번 나오지 않는다.
func songOptions(ans song, pool []song, rnd *rand.Rand) []string {
	opts := []string{ans.label()}
	used := map[int64]bool{ans.id: true}
	tiers := []func(song) bool{
		func(s song) bool { return s.artist == ans.artist },
		func(s song) bool { return s.genre == ans.genre && abs(s.year-ans.year) <= 3 },
		func(song) bool { return true },
	}
	for _, ok := range tiers {
		for _, i := range rnd.Perm(len(pool)) {
			s := pool[i]
			if len(opts) < 4 && !used[s.id] && s.album != ans.album && ok(s) { // 같은 앨범 이미지는 보기에서 구분이 안 된다
				used[s.id] = true
				opts = append(opts, s.label())
			}
		}
	}
	return opts
}

// yearOptions: 정답 ±1..6 중 올해 이하인 다른 연도 3개 + 정답. 3개를 못 채우면 nil.
func yearOptions(ans, thisYear int, rnd *rand.Rand) []string {
	var others []int
	for d := -6; d <= 6; d++ {
		if y := ans + d; d != 0 && y <= thisYear {
			others = append(others, y)
		}
	}
	if len(others) < 3 {
		return nil
	}
	rnd.Shuffle(len(others), func(i, j int) { others[i], others[j] = others[j], others[i] })
	opts := []string{strconv.Itoa(ans)}
	for _, y := range others[:3] {
		opts = append(opts, strconv.Itoa(y))
	}
	return opts
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// descLeaks: 설명에 제목이나 가수 이름이 들어 있으면 true(소문자·공백·괄호 글자·기호 무시). 제목의 괄호 부분을 뺀 이름도 본다.
func descLeaks(desc, title, artist string) bool {
	d := normText(desc)
	for _, s := range []string{title, artist} {
		stripped := strings.TrimSuffix(airec.DedupeKey(s, ""), "|")
		for _, n := range []string{normText(s), stripped} {
			if n != "" && strings.Contains(d, n) {
				return true
			}
		}
	}
	return false
}

// normText: 소문자로 바꾸고 공백·기호를 뺀다(괄호 안 글자는 남긴다).
func normText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// firstSentences: 앞 n문장. '.', '!', '?' 뒤에 공백이나 끝이 오면 문장 끝.
func firstSentences(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	count := 0
	for i, c := range r {
		if (c == '.' || c == '!' || c == '?') && (i+1 == len(r) || r[i+1] == ' ' || r[i+1] == '\n') {
			if count++; count == n {
				return string(r[:i+1])
			}
		}
	}
	return string(r)
}

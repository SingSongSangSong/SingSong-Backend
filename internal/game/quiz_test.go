package game

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	"strconv"
	"testing"
	"time"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var ctx = context.Background()

func seedQuizSongs(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		_, err := db.Exec(`insert into song_info (song_name, artist_name, album, year, lyrics_summary, melon_likes, genre, song_number)
			values ($1,$2,$3,$4,'설명 첫 문장. 둘째 문장. 셋째 문장.',$5,'발라드',$6)`,
			fmt.Sprintf("곡%d", i), fmt.Sprintf("가수%d", i), fmt.Sprintf("http://img/%d", i), 2000+i%20, 10000-i, 1000+i)
		require.NoError(t, err)
	}
}

func TestKSTDate(t *testing.T) {
	assert.Equal(t, "2026-12-16", KSTDate(time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC))) // KST 00:00
	assert.Equal(t, "2026-12-15", KSTDate(time.Date(2026, 12, 15, 14, 59, 59, 0, time.UTC)))
}

func TestFirstSentencesAndLeak(t *testing.T) {
	assert.Equal(t, "가. 나!", firstSentences("가. 나! 다? 라", 2))
	assert.Equal(t, "3.5도 좋다", firstSentences("3.5도 좋다", 2))
	assert.True(t, descLeaks("이 곡은 Hello 같은 노래", "Hello (Live)", "가수"))
	assert.False(t, descLeaks("조용한 노래", "Hello", "가수"))
}

func TestEnsureQuizShapeAndSameForEveryone(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedQuizSongs(t, db, 40)
	q1, err := EnsureQuiz(ctx, db, "2026-12-15", rand.New(rand.NewSource(1)))
	require.NoError(t, err)
	q2, err := EnsureQuiz(ctx, db, "2026-12-15", rand.New(rand.NewSource(2)))
	require.NoError(t, err)
	assert.Equal(t, q1, q2)
	kinds := map[string]int{}
	for _, q := range q1 {
		kinds[q.Kind]++
		require.Len(t, q.Options, 4)
		seen := map[string]bool{}
		for _, o := range q.Options {
			seen[o] = true
		}
		assert.Len(t, seen, 4)
		assert.True(t, q.Answer >= 0 && q.Answer < 4)
	}
	assert.Equal(t, map[string]int{"cover": 2, "year": 2, "desc": 1}, kinds)
}

func TestQuizSkipsLeakyDescriptionsAndRecentSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedQuizSongs(t, db, 40)
	// 같은 제목·가수의 MR 줄
	_, err := db.Exec(`insert into song_info (song_name, artist_name, album, year, lyrics_summary, melon_likes, genre, song_number, is_mr)
		select song_name, artist_name, album, year, lyrics_summary, melon_likes, genre, song_number+5000, true from song_info`)
	require.NoError(t, err)
	// 설명에 제목이 든 곡만 남기고, 1020만 안전
	_, err = db.Exec(`update song_info set lyrics_summary = song_name || ' 노래. 둘째.' where song_number <> 1020`)
	require.NoError(t, err)
	// 어제 문제에 쓴 곡: 1000~1009
	rows, err := db.Query(`select song_info_id from song_info where song_number between 1000 and 1009`)
	require.NoError(t, err)
	var recent []Question
	for rows.Next() {
		var id int64
		require.NoError(t, rows.Scan(&id))
		recent = append(recent, Question{SongID: id})
	}
	require.NoError(t, rows.Close())
	b, _ := json.Marshal(recent)
	_, err = db.Exec(`insert into quiz_day (quiz_date, questions) values ('2026-12-14', $1)`, b)
	require.NoError(t, err)

	recentSet := map[int64]bool{}
	for _, r := range recent {
		recentSet[r.SongID] = true
	}
	for seed := int64(1); seed <= 5; seed++ {
		_, err = db.Exec(`delete from quiz_day where quiz_date = '2026-12-15'`)
		require.NoError(t, err)
		qs, err := EnsureQuiz(ctx, db, "2026-12-15", rand.New(rand.NewSource(seed)))
		require.NoError(t, err)
		for _, q := range qs {
			var num int
			var isMR bool
			require.NoError(t, db.QueryRow(`select song_number, is_mr from song_info where song_info_id=$1`, q.SongID).Scan(&num, &isMR))
			assert.False(t, isMR)
			assert.False(t, recentSet[q.SongID], "recent song reused")
			if q.Kind == "desc" {
				assert.Equal(t, 1020, num)
			}
			seen := map[string]bool{}
			for _, o := range q.Options {
				seen[o] = true
			}
			assert.Len(t, seen, 4, "MR twin or duplicate in options")
		}
	}
}

func TestQuizYearOptions(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedQuizSongs(t, db, 40)
	_, err := db.Exec(`update song_info set year = 2024 + song_number % 2`)
	require.NoError(t, err)
	qs, err := EnsureQuiz(ctx, db, "2025-06-01", rand.New(rand.NewSource(3)))
	require.NoError(t, err)
	n := 0
	for _, q := range qs {
		if q.Kind != "year" {
			continue
		}
		n++
		var ans int
		require.NoError(t, db.QueryRow(`select year from song_info where song_info_id=$1`, q.SongID).Scan(&ans))
		assert.Equal(t, strconv.Itoa(ans), q.Options[q.Answer])
		seen := map[int]bool{}
		for _, o := range q.Options {
			y, err := strconv.Atoi(o)
			require.NoError(t, err)
			seen[y] = true
			assert.True(t, y >= ans-6 && y <= ans+6)
			assert.LessOrEqual(t, y, 2025)
		}
		assert.Len(t, seen, 4)
	}
	assert.Equal(t, 2, n)
}

func TestEnsureQuizTooFewSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedQuizSongs(t, db, 3)
	_, err := EnsureQuiz(ctx, db, "2026-12-15", rand.New(rand.NewSource(1)))
	assert.ErrorIs(t, err, ErrNoQuiz)
}

func TestQuizBracketedTitleInDescriptionLeaks(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedQuizSongs(t, db, 40)
	_, err := db.Exec(`update song_info set lyrics_summary = '[' || song_name || '] 노래. 둘째.' where song_number <> 1020`)
	require.NoError(t, err)
	for seed := int64(1); seed <= 5; seed++ {
		_, err = db.Exec(`delete from quiz_day`)
		require.NoError(t, err)
		qs, err := EnsureQuiz(ctx, db, "2026-12-15", rand.New(rand.NewSource(seed)))
		require.NoError(t, err)
		for _, q := range qs {
			if q.Kind == "desc" {
				assert.Equal(t, "곡20", q.Title)
			}
		}
	}
}

func TestQuizFutureYearSongNotUsedForYear(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedQuizSongs(t, db, 40)
	_, err := db.Exec(`update song_info set year = 2035 where song_number < 1030`)
	require.NoError(t, err)
	for seed := int64(1); seed <= 10; seed++ {
		_, err = db.Exec(`delete from quiz_day`)
		require.NoError(t, err)
		qs, err := EnsureQuiz(ctx, db, "2026-12-15", rand.New(rand.NewSource(seed)))
		require.NoError(t, err)
		for _, q := range qs {
			if q.Kind == "year" {
				var y int
				require.NoError(t, db.QueryRow(`select year from song_info where song_info_id=$1`, q.SongID).Scan(&y))
				assert.LessOrEqual(t, y, 2026)
			}
		}
	}
}

func TestQuizCoverOptionsHaveDistinctCovers(t *testing.T) {
	db := pkg.NewTestPG(t)
	seedQuizSongs(t, db, 40)
	// 같은 가수 곡 12개가 한 앨범 이미지를 공유한다.
	_, err := db.Exec(`update song_info set artist_name='같은가수', album='http://img/same' where song_number < 1012`)
	require.NoError(t, err)
	albums := map[string]string{}
	rows, err := db.Query(`select song_name || ' - ' || artist_name, album from song_info`)
	require.NoError(t, err)
	for rows.Next() {
		var l, a string
		require.NoError(t, rows.Scan(&l, &a))
		albums[l] = a
	}
	require.NoError(t, rows.Close())
	for seed := int64(1); seed <= 10; seed++ {
		_, err = db.Exec(`delete from quiz_day`)
		require.NoError(t, err)
		qs, err := EnsureQuiz(ctx, db, "2026-12-15", rand.New(rand.NewSource(seed)))
		require.NoError(t, err)
		for _, q := range qs {
			if q.Kind != "cover" {
				continue
			}
			same := 0
			for _, o := range q.Options {
				if albums[o] == q.Album {
					same++
				}
			}
			assert.Equal(t, 1, same, "seed %d options %v", seed, q.Options)
		}
	}
}

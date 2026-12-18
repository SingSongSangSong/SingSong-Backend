package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addProviderMember(t *testing.T, db *sql.DB, provider string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider) values (gen_random_uuid()::text, $1) returning member_id`, provider).Scan(&id))
	return id
}

func act(t *testing.T, db *sql.DB, member, song int64, kind string, score float64, ago string) {
	t.Helper()
	_, err := db.Exec(`insert into member_action (member_id, song_info_id, action_type, action_score, created_at) values ($1,$2,$3,$4, now() - $5::interval)`,
		member, song, kind, score, ago)
	require.NoError(t, err)
}

func popularSung(t *testing.T, db *sql.DB, memberID int64) []int64 {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/recommend/popular-sung", "")
	c.Set("memberId", memberID)
	PopularSung(db)(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out struct {
		Data struct {
			Songs []map[string]any `json:"songs"`
		}
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.NotNil(t, out.Data.Songs, "songs must be [] not null")
	ids := []int64{}
	for _, s := range out.Data.Songs {
		assert.NotContains(t, s, "people")
		ids = append(ids, int64(s["songId"].(float64)))
	}
	return ids
}

// two people on each of n songs; song i gets an extra SING from a so scores fall with i
func popularFixture(t *testing.T, db *sql.DB, n int) (songs []int64) {
	a, b := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "APPLE_KEY")
	for i := 0; i < n; i++ {
		s := addTestSong(t, db, i)
		songs = append(songs, s)
		act(t, db, a, s, "KEEP", 2, "1 day")
		act(t, db, b, s, "KEEP", 2, "1 day")
		for j := 0; j < n-i; j++ {
			act(t, db, a, s, "SING", 3, "1 hour")
		}
	}
	return songs
}

func TestPopularSungBelowThresholdEmpty(t *testing.T) {
	db := pkg.NewTestPG(t)
	popularFixture(t, db, 4)
	assert.Empty(t, popularSung(t, db, addTestMember(t, db)))
}

func TestPopularSungRanksByScoreAndCaps(t *testing.T) {
	db := pkg.NewTestPG(t)
	songs := popularFixture(t, db, 12)
	assert.Equal(t, songs[:10], popularSung(t, db, addTestMember(t, db)))
}

func TestPopularSungOnePersonManyTimes(t *testing.T) {
	db := pkg.NewTestPG(t)
	songs := popularFixture(t, db, 5)
	solo, m := addTestSong(t, db, 99), addProviderMember(t, db, "kakao")
	for i := 0; i < 20; i++ {
		act(t, db, m, solo, "SING", 3, "1 hour")
	}
	got := popularSung(t, db, m)
	assert.Equal(t, songs, got)
	assert.NotContains(t, got, solo)
}

func TestPopularSungSkipsSampleOldDeleted(t *testing.T) {
	db := pkg.NewTestPG(t)
	songs := popularFixture(t, db, 5)
	x, y := addProviderMember(t, db, "SAMPLE"), addProviderMember(t, db, "SAMPLE")
	sampleSong, oldSong, gone := addTestSong(t, db, 50), addTestSong(t, db, 51), addTestSong(t, db, 52)
	real1, real2 := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	for i := 0; i < 10; i++ {
		act(t, db, x, sampleSong, "SING", 3, "1 hour")
		act(t, db, y, sampleSong, "SING", 3, "1 hour")
		act(t, db, real1, oldSong, "SING", 3, "31 days")
		act(t, db, real2, oldSong, "SING", 3, "31 days")
		act(t, db, real1, gone, "SING", 3, "1 hour")
		act(t, db, real2, gone, "SING", 3, "1 hour")
	}
	_, err := db.Exec(`update song_info set deleted_at = now() where song_info_id = $1`, gone)
	require.NoError(t, err)
	// a removed action and a left member do not count either
	deletedAct := addTestSong(t, db, 53)
	act(t, db, real1, deletedAct, "SING", 3, "1 hour")
	act(t, db, real2, deletedAct, "SING", 3, "1 hour")
	_, err = db.Exec(`update member_action set deleted_at = now() where song_info_id = $1 and member_id = $2`, deletedAct, real2)
	require.NoError(t, err)
	leftSong, left := addTestSong(t, db, 54), addProviderMember(t, db, "kakao")
	act(t, db, real1, leftSong, "SING", 3, "1 hour")
	act(t, db, left, leftSong, "SING", 3, "1 hour")
	_, err = db.Exec(`update member set deleted_at = now() where member_id = $1`, left)
	require.NoError(t, err)

	got := popularSung(t, db, addTestMember(t, db))
	assert.ElementsMatch(t, songs, got)
}

package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildChartFillsFromPopularity(t *testing.T) {
	db, rdb, ctx := pkg.NewTestPG(t), pkg.NewTestRedis(t), context.Background()
	for i := 1; i <= 25; i++ {
		_, err := db.Exec(`insert into song_info(song_name, artist_name, song_number, popularity) values ($1,'a',$2,$3)`,
			fmt.Sprintf("s%d", i), 1000+i, float32(i)/100)
		require.NoError(t, err)
	}
	// 같은 순간(KST 2026-12-02 13:30)을 UTC로 넘겨도 키는 KST 시각이어야 한다.
	now := time.Date(2026, 12, 2, 4, 30, 0, 0, time.UTC)
	require.NoError(t, BuildChart(ctx, db, rdb, now))

	for _, key := range []string{"2026-12-02-13-Hot_Trend_MIXED_ALL", "2026-12-02-14-Hot_Trend_MIXED_ALL"} {
		v, err := rdb.Get(ctx, key).Result()
		require.NoError(t, err, key)
		var songs []V2RedisChartResponse
		require.NoError(t, json.Unmarshal([]byte(v), &songs)) // 읽기 핸들러가 파싱하는 형식
		require.Len(t, songs, 20)
		assert.Equal(t, "s25", songs[0].SongName)
		assert.Equal(t, 1, songs[0].Ranking)
	}
	// 시간대/성별 15개 키 모두 존재
	n, err := rdb.Exists(ctx, "2026-12-02-13-Hot_Trend_MALE_40+", "2026-12-02-13-Hot_Trend_FEMALE_10").Result()
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
}

func TestBuildChartScoresAndSkipsMR(t *testing.T) {
	db, rdb, ctx := pkg.NewTestPG(t), pkg.NewTestRedis(t), context.Background()
	for i := 1; i <= 3; i++ {
		_, err := db.Exec(`insert into song_info(song_name, artist_name, song_number, popularity, is_mr) values ($1,'a',$2,$3,$4)`,
			fmt.Sprintf("s%d", i), 1000+i, float32(i), i == 3)
		require.NoError(t, err)
	}
	// s1에 남성 20대 회원 minChartMembers명 행동 -> 남성 20 차트 1위, MR(s3)은 폴백에서 제외
	for m := 1; m <= minChartMembers; m++ {
		insertAction(t, db, m, 1)
	}
	var err error
	now := time.Now()
	require.NoError(t, BuildChart(ctx, db, rdb, now))

	base, _ := chartKeyBase(now)
	v, err := rdb.Get(ctx, base+"_MALE_20").Result()
	require.NoError(t, err)
	var songs []SongStruct
	require.NoError(t, json.Unmarshal([]byte(v), &songs))
	require.Len(t, songs, 2)
	assert.Equal(t, "s1", songs[0].SongName)
	assert.Equal(t, "s2", songs[1].SongName)
}

func TestBuildChartEmptyDB(t *testing.T) {
	db, rdb, ctx := pkg.NewTestPG(t), pkg.NewTestRedis(t), context.Background()
	now := time.Now()
	require.NoError(t, BuildChart(ctx, db, rdb, now))
	base, _ := chartKeyBase(now)
	v, err := rdb.Get(ctx, base+"_MIXED_ALL").Result()
	require.NoError(t, err)
	assert.Equal(t, "[]", v)
}

func TestChartSkipsUnknownOnly(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 1; i <= 2; i++ {
		_, err := db.Exec(`insert into song_info(song_name, artist_name, song_number) values ($1,'a',$2)`, fmt.Sprintf("s%d", i), 1000+i)
		require.NoError(t, err)
	}
	_, err := db.Exec(`insert into member_action(member_id, gender, birthyear, song_info_id, action_type, action_score)
		values (1,'MALE', extract(year from now())::int - 24, 1, 'LIKE', 5), (1,'MALE', extract(year from now())::int - 24, 2, 'UNKNOWN', 0)`)
	require.NoError(t, err)
	songs, err := queryHistory(context.Background(), db)
	require.NoError(t, err)
	require.Len(t, songs, 1)
	assert.Equal(t, "s1", songs[0].SongName)
}

func insertSongs(t *testing.T, db *sql.DB, n int) {
	for i := 1; i <= n; i++ {
		_, err := db.Exec(`insert into song_info(song_name, artist_name, song_number, popularity) values ($1,'a',$2,$3)`,
			fmt.Sprintf("s%d", i), 1000+i, float32(i)/100)
		require.NoError(t, err)
	}
}

// 남성 24세 회원 memberID가 songID에 LIKE(5점)
func insertAction(t *testing.T, db *sql.DB, memberID, songID int) {
	_, err := db.Exec(`insert into member_action(member_id, gender, birthyear, song_info_id, action_type, action_score)
		values ($1,'MALE', extract(year from now())::int - 24, $2, 'LIKE', 5)`, memberID, songID)
	require.NoError(t, err)
}

func insertPicks(t *testing.T, db *sql.DB, gender, age string, songIDs ...int) {
	for i, id := range songIDs {
		_, err := db.Exec(`insert into chart_pick(gender, age_group, position, song_info_id) values ($1,$2,$3,$4)`, gender, age, i+1, id)
		require.NoError(t, err)
	}
}

func chartNames(t *testing.T, rdb *redis.Client, now time.Time, cell string) []string {
	base, _ := chartKeyBase(now)
	v, err := rdb.Get(context.Background(), base+"_"+cell).Result()
	require.NoError(t, err)
	var songs []SongStruct
	require.NoError(t, json.Unmarshal([]byte(v), &songs))
	names := make([]string, len(songs))
	for i, s := range songs {
		names[i] = s.SongName
	}
	return names
}

func TestBuildChartNeedsTenMembers(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	insertSongs(t, db, 3)
	for m := 1; m <= 9; m++ {
		insertAction(t, db, m, 1) // s1: 회원 9명 -> 사용자 기반 아님
	}
	for m := 1; m <= 10; m++ {
		insertAction(t, db, m, 2) // s2: 회원 10명
	}
	now := time.Now()
	require.NoError(t, BuildChart(context.Background(), db, rdb, now))
	assert.Equal(t, []string{"s2", "s3", "s1"}, chartNames(t, rdb, now, "MALE_20"))
}

// 편집 차트가 회원 기반 곡보다 먼저 온다(2026-12-19 사용자 결정).
func TestBuildChartPicksBeforeMembers(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	insertSongs(t, db, 3)
	for m := 1; m <= minChartMembers; m++ {
		insertAction(t, db, m, 1) // s1: 회원 기반
	}
	insertPicks(t, db, "MALE", "20", 3, 2)
	now := time.Now()
	require.NoError(t, BuildChart(context.Background(), db, rdb, now))
	assert.Equal(t, []string{"s3", "s2", "s1"}, chartNames(t, rdb, now, "MALE_20"))
}

func TestBuildChartPicksThenPopular(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	insertSongs(t, db, 25)
	insertPicks(t, db, "MIXED", "ALL", 1, 2)
	now := time.Now()
	require.NoError(t, BuildChart(context.Background(), db, rdb, now))
	mixed := chartNames(t, rdb, now, "MIXED_ALL")
	require.Len(t, mixed, 20)
	assert.Equal(t, []string{"s1", "s2", "s25"}, mixed[:3])
	assert.Equal(t, "s25", chartNames(t, rdb, now, "FEMALE_10")[0])
}

func TestBuildChartPicksSkipDuplicates(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	insertSongs(t, db, 2)
	for m := 1; m <= minChartMembers; m++ {
		insertAction(t, db, m, 1)
	}
	insertPicks(t, db, "MALE", "20", 1, 2)
	now := time.Now()
	require.NoError(t, BuildChart(context.Background(), db, rdb, now))
	assert.Equal(t, []string{"s1", "s2"}, chartNames(t, rdb, now, "MALE_20"))
}

func TestBuildChartWithoutPickTable(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	insertSongs(t, db, 25)
	_, err := db.Exec(`drop table chart_pick`)
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, BuildChart(context.Background(), db, rdb, now))
	assert.Equal(t, "s25", chartNames(t, rdb, now, "MIXED_ALL")[0])
}

func TestBuildChartPickListedTwiceShowsOnce(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	insertSongs(t, db, 2)
	insertPicks(t, db, "MALE", "20", 1, 1, 2)
	now := time.Now()
	require.NoError(t, BuildChart(context.Background(), db, rdb, now))
	assert.Equal(t, []string{"s1", "s2"}, chartNames(t, rdb, now, "MALE_20"))
}

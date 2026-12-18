package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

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
	// s1에 남성 20대 행동 -> 남성 20 차트 1위, MR(s3)은 폴백에서 제외
	_, err := db.Exec(`insert into member_action(member_id, gender, birthyear, song_info_id, action_type, action_score)
		values (1,'MALE', extract(year from now())::int - 24, 1, 'LIKE', 5)`)
	require.NoError(t, err)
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

package pkg

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaApplies(t *testing.T) {
	db := NewTestPG(t)
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from information_schema.tables where table_schema='public'`).Scan(&n))
	assert.Equal(t, 52, n) // 30 + melon_search(크롤러 전용) + song_embedding + member_preference + quiz_day + quiz_answer + worldcup_play + kono + kono_rating + weekly_playlist + weekly_playlist_song + chart_pick + keep_list_report + room + member_song_key + song_foreign_name + member_marketing_consent + sing_web_count + member_location_consent + kono_song + kono_song_pick + location_log + starter_song
	require.NoError(t, db.QueryRow(`select count(*) from pg_extension where extname='vector'`).Scan(&n))
	assert.Equal(t, 1, n)
	require.NoError(t, db.QueryRow(`select count(*) from pg_indexes where tablename='song_info' and indexdef like '%gin_trgm_ops%'`).Scan(&n))
	assert.Equal(t, 4, n)
	require.NoError(t, db.QueryRow(`select count(*) from information_schema.columns where table_name='song_info' and column_name in ('popularity','tagged_at','band','hiphop','jpop','musical','melon_likes')`).Scan(&n))
	assert.Equal(t, 7, n)
}

func TestUpdatedAtTrigger(t *testing.T) {
	db := NewTestPG(t)
	_, err := db.Exec(`insert into member (email, provider, updated_at) values ('a@a.com','KAKAO','2000-01-01')`)
	require.NoError(t, err)
	_, err = db.Exec(`update member set nickname='x' where email='a@a.com'`)
	require.NoError(t, err)
	var recent bool
	require.NoError(t, db.QueryRow(`select updated_at > now() - interval '1 minute' from member where email='a@a.com'`).Scan(&recent))
	assert.True(t, recent)
}

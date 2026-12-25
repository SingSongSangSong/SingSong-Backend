package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addHistory(db *sql.DB, member int64, kind any) error {
	_, err := db.Exec(`insert into notification_history (member_id, title, body, kind, sent_on) values ($1, 't', 'b', $2, '2026-12-26')`, member, kind)
	return err
}

func TestListNotificationsHidesPush(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addProviderMember(t, db, "Kakao")
	require.NoError(t, addHistory(db, m, nil))
	require.NoError(t, addHistory(db, m, "NEW_SONG"))

	c, rec := pkg.NewTestGinContext("GET", "/notifications/my", "")
	c.Set("memberId", m)
	ListNotifications(db)(c)

	var res struct{ Data NotificationPageResponse }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Len(t, res.Data.Notifications, 1)
}

func TestNotificationHistoryOncePerKindADay(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addProviderMember(t, db, "Kakao")
	require.NoError(t, addHistory(db, m, "NEW_SONG"))
	assert.ErrorContains(t, addHistory(db, m, "NEW_SONG"), "notification_history_push_once")
	assert.NoError(t, addHistory(db, m, "PEER_CHART"))
	assert.NoError(t, addHistory(db, m, nil))
	assert.NoError(t, addHistory(db, m, nil))
}

func TestSongInfoInsertedAtDefault(t *testing.T) {
	db := pkg.NewTestPG(t)
	var set bool
	require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, song_number) values ('s', 'a', 1) returning inserted_at is not null`).Scan(&set))
	assert.True(t, set)
}

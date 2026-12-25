package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	firebase "firebase.google.com/go/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"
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

var pushVerb = regexp.MustCompile(`%(\[\d+\])?[sd]`)

func TestPushText(t *testing.T) {
	for ko, langs := range pushTexts {
		require.Len(t, langs, len(singLangs), ko)
		n := len(pushVerb.FindAllString(ko, -1))
		for _, lang := range singLangs {
			text := langs[lang]
			assert.NotEmpty(t, text, "%s %s", lang, ko)
			assert.Len(t, pushVerb.FindAllString(text, -1), n, "%s %s", lang, ko)
			assert.NotRegexp(t, "[가-힣]", strings.Replace(text, "(광고)", "", 1), "%s %s", lang, ko)
			assert.Equal(t, strings.HasPrefix(ko, "(광고)"), strings.HasPrefix(text, "(광고)"), "%s %s", lang, ko)
		}
	}
	assert.Equal(t, "50% 할인", pushIn("en", "50% 할인"), "an announcement is sent as written")
	assert.Equal(t, "댓글에 새로운 답글이 달렸어요!", pushIn("", "댓글에 새로운 답글이 달렸어요!"))
}

// One member, a Korean phone and a Vietnamese phone.
func TestSendNotificationByPhoneLang(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addProviderMember(t, db, "kakao")
	ActivateDeviceToken(db, "ko1", m, "")
	ActivateDeviceToken(db, "vi1", m, "vi")
	got := map[string][3]string{}
	var mu sync.Mutex
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		var req struct {
			Message struct {
				Token        string
				Notification struct{ Title, Body string }
				Apns         struct {
					Payload struct {
						Aps struct{ Alert struct{ Title string } }
					}
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		mu.Lock()
		got[req.Message.Token] = [3]string{req.Message.Notification.Title, req.Message.Notification.Body, req.Message.Apns.Payload.Aps.Alert.Title}
		mu.Unlock()
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"name":"projects/p/messages/1"}`))}, nil
	})
	app, err := firebase.NewApp(t.Context(), &firebase.Config{ProjectID: "p"}, option.WithHTTPClient(&http.Client{Transport: rt}))
	require.NoError(t, err)

	const ko = "게시글에 새로운 댓글이 달렸어요!"
	SendNotification(db, app, NotificationMessage{Title: ko, Body: "좋아요 ㅎㅎ", ReceiverMemberIds: []int64{m}, ScreenType: HomeScreen})
	vi := pushTexts[ko]["vi"]
	assert.Equal(t, map[string][3]string{"ko1": {ko, "좋아요 ㅎㅎ", ko}, "vi1": {vi, "좋아요 ㅎㅎ", vi}}, got)
}

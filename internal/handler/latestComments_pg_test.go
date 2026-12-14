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

func insMember(t *testing.T, db *sql.DB, email, provider, nickname string) int64 {
	var id int64
	require.NoError(t, db.QueryRow(`insert into member(email, provider, nickname) values ($1, $2, $3) returning member_id`,
		email, provider, nickname).Scan(&id))
	return id
}

func insSong(t *testing.T, db *sql.DB) int64 {
	var id int64
	require.NoError(t, db.QueryRow(`insert into song_info(song_name, artist_name, song_number) values ('거리에서', '성시경', 16503) returning song_info_id`).Scan(&id))
	return id
}

func TestGetLatestCommentsFiltersGuestAndEmpty(t *testing.T) {
	db := pkg.NewTestPG(t)
	member := insMember(t, db, "m@t.com", "KAKAO", "가수왕")
	guest := insMember(t, db, "g@t.com", "Anonymous", "Anonymous")
	song := insSong(t, db)
	for _, c := range []struct {
		member  int64
		content any
	}{
		{member, "노래방 필수곡이에요"}, {member, "***"}, {member, "ㅋㅋㅋㅋㅋ"}, {member, "good"}, {member, nil},
		{guest, "게스트가 쓴 긴 댓글입니다"},
	} {
		_, err := db.Exec(`insert into comment(song_info_id, member_id, content) values ($1, $2, $3)`, song, c.member, c.content)
		require.NoError(t, err)
	}

	c, w := pkg.NewTestGinContext("GET", "/v1/comment/latest?size=10", "")
	c.Set("memberId", member)
	GetLatestComments(db)(c)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	body := w.Body.String()
	assert.Contains(t, body, "노래방 필수곡이에요")
	assert.Contains(t, body, "good")
	for _, s := range []string{"***", "ㅋㅋㅋㅋㅋ", "게스트가 쓴"} {
		assert.NotContains(t, body, s)
	}
	var res struct{ Data []json.RawMessage }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
	assert.Equal(t, 2, len(res.Data))
}

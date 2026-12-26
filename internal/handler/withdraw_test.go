package handler

import (
	"SingSong-Server/internal/pkg"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 탈퇴하면 이메일·성별·출생연도가 회원 행과 복사본(활동 기록·곡 평가)에서 지워지고, 다른 회원은 그대로다.
func TestWithdrawErasesPersonalData(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	song := insSong(t, db)
	join := func(email string) int64 {
		id := insMember(t, db, email, "KAKAO_KEY", "가수왕")
		_, err := db.Exec(`update member set gender = 'FEMALE', birthyear = 1995 where member_id = $1`, id)
		require.NoError(t, err)
		_, err = db.Exec(`insert into member_action (member_id, gender, birthyear, song_info_id, action_type, action_score) values ($1, 'FEMALE', 1995, $2, 'SING', 3)`, id, song)
		require.NoError(t, err)
		_, err = db.Exec(`insert into song_review (member_id, gender, birthyear, song_info_id, song_review_option_id) values ($1, 'FEMALE', 1995, $2, 1)`, id, song)
		require.NoError(t, err)
		_, err = db.Exec(`insert into llm_search_log (member_id, search_text, plan) values ($1, '발라드', '{"understood":"x"}')`, id)
		require.NoError(t, err)
		_, err = db.Exec(`insert into member_song_key (member_id, song_info_id, song_key) values ($1, $2, -2)`, id, song)
		require.NoError(t, err)
		return id
	}
	gone, stay := join("gone@t.com"), join("stay@t.com")

	code, _ := callKeep(t, Withdraw(db, rdb), gone, "POST", "/", `{"refreshToken":"x"}`)
	require.Equal(t, http.StatusOK, code)

	assert.Equal(t, 1, countRows(t, db, "member where member_id = $1 and email = '' and deleted_at is not null", gone))
	assert.Equal(t, 1, countRows(t, db, "member where member_id = $1 and email = 'stay@t.com'", stay))
	assert.Equal(t, 0, countRows(t, db, "member_song_key where member_id = $1", gone))
	assert.Equal(t, 1, countRows(t, db, "member_song_key where member_id = $1", stay))
	assert.Equal(t, 1, countRows(t, db, "llm_search_log where member_id = $1 and plan is null", gone))
	assert.Equal(t, 1, countRows(t, db, "llm_search_log where member_id = $1 and plan is not null", stay))
	for _, table := range []string{"member", "member_action", "song_review"} {
		assert.Equal(t, 1, countRows(t, db, table+" where member_id = $1 and gender is null and birthyear is null", gone), table)
		assert.Equal(t, 1, countRows(t, db, table+" where member_id = $1 and gender = 'FEMALE' and birthyear = 1995", stay), table)
	}
}

// 이메일을 비운 탈퇴 회원이 여럿이어도 unique(email, provider, not_archived)에 걸리지 않고, 같은 이메일로 다시 가입된다.
func TestWithdrawThenRejoin(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	for range 3 {
		id := insMember(t, db, "again@t.com", "KAKAO_KEY", "가수왕")
		code, _ := callKeep(t, Withdraw(db, rdb), id, "POST", "/", `{"refreshToken":"x"}`)
		require.Equal(t, http.StatusOK, code)
	}
	assert.Equal(t, 3, countRows(t, db, "member where email = ''"))
}

// The code may reach prod before the plan column does: leaving must still work.
func TestWithdrawWithoutPlanColumn(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	_, err := db.Exec(`alter table llm_search_log drop column plan`)
	require.NoError(t, err)
	id := addTestMember(t, db)
	c, rec := pkg.NewTestGinContext("POST", "/withdraw", `{"refreshToken":"r"}`)
	c.Set("memberId", id)
	Withdraw(db, rdb)(c)
	assert.Equal(t, 200, rec.Code, rec.Body.String())
	assert.Equal(t, 1, countRows(t, db, "member where member_id = $1 and deleted_at is not null", id))
}

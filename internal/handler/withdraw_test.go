package handler

import (
	"SingSong-Server/internal/pkg"
	"net/http"
	"strconv"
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

	code, _ := callKeep(t, Withdraw(db, rdb, nil), gone, "POST", "/", `{"refreshToken":"x"}`)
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
		code, _ := callKeep(t, Withdraw(db, rdb, nil), id, "POST", "/", `{"refreshToken":"x"}`)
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
	Withdraw(db, rdb, nil)(c)
	assert.Equal(t, 200, rec.Code, rec.Body.String())
	assert.Equal(t, 1, countRows(t, db, "member where member_id = $1 and deleted_at is not null", id))
}

// 코노 평가는 탈퇴해도 남지만 누구 것인지는 끊긴다. 평균에는 계속 들어간다.
func TestWithdrawKeepsKonoRatingsAnonymously(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	k := addKono(t, db, "k", 37.5, 127.5, true, false)
	id := strconv.FormatInt(k, 10)
	a, b, stay, sample := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao"), addProviderMember(t, db, "SAMPLE")
	for m, mic := range map[int64]int{a: 3, b: 3, stay: 1, sample: 1} {
		rate(t, db, m, k, map[string]any{"mic": mic}, "1 day")
	}
	for _, m := range []int64{a, b, sample} {
		code, _ := callKeep(t, Withdraw(db, rdb, nil), m, "POST", "/", `{"refreshToken":"x"}`)
		require.Equal(t, http.StatusOK, code)
	}

	assert.Equal(t, 0, countRows(t, db, "kono_rating where member_id in ($1, $2)", a, b))
	assert.Equal(t, 2, countRows(t, db, "kono_rating where member_id is null and mic = 3 and updated_at = date_trunc('day', updated_at)"), "the exact time could point back to the person")
	assert.Equal(t, 1, countRows(t, db, "kono_rating where member_id = $1", stay))
	_, d := konoDetailWith(t, db, rdb, id, fakeLookup("", "", nil))
	assert.EqualValues(t, 3, d["raters"], "test accounts still do not count")
	assert.Equal(t, map[string]any{"avg": 2.33, "count": 3.0}, d["ratings"].(map[string]any)["mic"])

	assert.Equal(t, http.StatusBadRequest, konoRate(t, db, a, id, `{"mic":1}`), "a token that outlives the member")
	assert.Equal(t, http.StatusOK, konoRate(t, db, stay, id, `{"mic":2}`))
	assert.Equal(t, 1, countRows(t, db, "kono_rating where member_id = $1 and mic = 2", stay), "rating again still overwrites")
}

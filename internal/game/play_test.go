package game

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"SingSong-Server/internal/pkg"
)

func TestJudge(t *testing.T) {
	o := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	in, rem := Judge(o, o.Add(1200*time.Millisecond))
	assert.True(t, in)
	assert.Equal(t, 3800, rem)
	in, rem = Judge(o, o.Add(6500*time.Millisecond))
	assert.True(t, in)
	assert.Equal(t, 0, rem)
	in, rem = Judge(o, o.Add(7001*time.Millisecond))
	assert.False(t, in)
	assert.Equal(t, 0, rem)
}

func TestStreak(t *testing.T) {
	db := pkg.NewTestPG(t)
	var id int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider) values ('s@b.c','kakao') returning member_id`).Scan(&id))
	finish := func(date string) {
		for no := 1; no <= QuestionCount; no++ {
			_, err := db.Exec(`insert into quiz_answer (member_id, quiz_date, question_no, opened_at, answered_at, choice) values ($1,$2,$3, now(), now(), 0)`, id, date, no)
			require.NoError(t, err)
		}
	}
	now := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC) // KST 12:00
	finish("2026-12-13")
	finish("2026-12-14")
	n, err := Streak(ctx, db, id, "2026-12-15", now)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	finish("2026-12-15")
	n, _ = Streak(ctx, db, id, "2026-12-15", now)
	assert.Equal(t, 3, n)

	var id2 int64
	require.NoError(t, db.QueryRow(`insert into member (email, provider) values ('s2@b.c','kakao') returning member_id`).Scan(&id2))
	id = id2
	finish("2026-12-13")
	n, _ = Streak(ctx, db, id, "2026-12-15", now)
	assert.Equal(t, 0, n)
	finish("2026-12-15")
	n, _ = Streak(ctx, db, id, "2026-12-15", now)
	assert.Equal(t, 1, n)
}

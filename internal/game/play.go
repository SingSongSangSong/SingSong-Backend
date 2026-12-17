package game

import (
	"context"
	"database/sql"
	"time"
)

// Judge: 연 시각부터 LimitMS+GraceMS 안에 답했는지, 남은 시간(ms).
func Judge(openedAt, answeredAt time.Time) (inTime bool, remainingMS int) {
	elapsed := int(answeredAt.Sub(openedAt).Milliseconds())
	if elapsed > LimitMS+GraceMS {
		return false, 0
	}
	return true, max(0, LimitMS-elapsed)
}

// finishedQ: "끝난 문제" 조건. $1 = 지금.
const finishedQ = `(answered_at is not null or opened_at + interval '7 seconds' < $1)`

// Streak: 오늘 끝났으면 오늘부터, 아니면 어제부터 거꾸로 빠짐없이 끝낸 날 수.
func Streak(ctx context.Context, db *sql.DB, memberID int64, today string, now time.Time) (int, error) {
	rows, err := db.QueryContext(ctx, `select to_char(quiz_date, 'YYYY-MM-DD') from quiz_answer where member_id = $2
		group by quiz_date having count(*) = 5 and bool_and(`+finishedQ+`)`, now, memberID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	done := map[string]bool{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return 0, err
		}
		done[d] = true
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	day, err := time.Parse("2006-01-02", today)
	if err != nil {
		return 0, err
	}
	if !done[today] {
		day = day.AddDate(0, 0, -1)
	}
	n := 0
	for ; done[day.Format("2006-01-02")]; day = day.AddDate(0, 0, -1) {
		n++
	}
	return n, nil
}

type RankRow struct {
	Rank        int    `json:"rank"`
	Nickname    string `json:"nickname"`
	Correct     int    `json:"correct"`
	RemainingMS int    `json:"remainingMs"`
	MemberID    int64  `json:"-"`
}

// Ranking: 5문제를 모두 끝낸 회원만. 맞힌 수 ↓, 남은 시간 합 ↓, 마지막 끝난 시각 ↑. me는 순위에 없으면 nil.
func Ranking(ctx context.Context, db *sql.DB, date string, now time.Time, memberID int64, limit int) (top []RankRow, me *RankRow, err error) {
	rows, err := db.QueryContext(ctx, `select rank, member_id, nickname, correct, remaining from (
			select row_number() over (order by count(*) filter (where correct) desc,
					coalesce(sum(remaining_ms) filter (where correct), 0) desc,
					max(coalesce(answered_at, opened_at + interval '7 seconds')),
					a.member_id) as rank,
				a.member_id, coalesce(m.nickname, '') as nickname,
				(count(*) filter (where correct))::int as correct,
				coalesce(sum(remaining_ms) filter (where correct), 0)::int as remaining
			from quiz_answer a join member m on m.member_id = a.member_id
			where a.quiz_date = $2
			group by a.member_id, m.nickname
			having count(*) = 5 and bool_and(`+finishedQ+`)
		) r where rank <= $3 or member_id = $4 order by rank`, now, date, limit, memberID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	top = []RankRow{}
	for rows.Next() {
		var r RankRow
		if err := rows.Scan(&r.Rank, &r.MemberID, &r.Nickname, &r.Correct, &r.RemainingMS); err != nil {
			return nil, nil, err
		}
		if r.Rank <= limit {
			top = append(top, r)
		}
		if r.MemberID == memberID {
			r := r
			me = &r
		}
	}
	return top, me, rows.Err()
}

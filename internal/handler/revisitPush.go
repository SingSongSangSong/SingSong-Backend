package handler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// 서버 광고 푸시(정보통신망법 50조): 동의 회원만, 한 사람 주 2개, 같은 종류 하루 1번.
const (
	PushNewSong   = "NEW_SONG"
	PushPeerChart = "PEER_CHART"
)

type PushSend func(ctx context.Context, tokens []string, title, body string, data map[string]string) (failed int, err error)

type PushStats struct {
	Targets, Sent, Failed int
	Skipped               map[string]int
}

// String: 로그 한 줄. 회원 id·토큰은 넣지 않는다.
func (s PushStats) String() string {
	keys := make([]string, 0, len(s.Skipped))
	for k := range s.Skipped {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s:%d", k, s.Skipped[k])
	}
	return fmt.Sprintf("targets=%d sent=%d failed=%d skipped=%s", s.Targets, s.Sent, s.Failed, strings.Join(parts, ","))
}

type pushTarget struct {
	MemberID  int64
	Gender    string
	Birthyear int
	Tokens    []string
}

// pushTargets: 광고 동의 + 켜진 기기 토큰이 있는 살아 있는 회원(샘플 계정 제외).
func pushTargets(ctx context.Context, db *sql.DB) ([]pushTarget, error) {
	rows, err := db.QueryContext(ctx, `
		select distinct m.member_id, coalesce(m.gender, ''), coalesce(m.birthyear, 0), t.device_token
		from member m
		join member_marketing_consent c on c.member_id = m.member_id and c.agreed
		join member_device_token t on t.member_id = m.member_id and t.is_activate = true and t.deleted_at is null
		where m.deleted_at is null and m.provider <> 'SAMPLE'
		  -- 같은 폰이 다른 회원에게도 켜져 있으면 남의 광고가 갈 수 있어 뺀다.
		  and not exists (select 1 from member_device_token o
			where o.device_token = t.device_token and o.member_id <> t.member_id and o.is_activate and o.deleted_at is null)
		order by m.member_id, t.device_token`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pushTarget
	for rows.Next() {
		var p pushTarget
		var tok string
		if err := rows.Scan(&p.MemberID, &p.Gender, &p.Birthyear, &tok); err != nil {
			return nil, err
		}
		if n := len(out); n > 0 && out[n-1].MemberID == p.MemberID {
			out[n-1].Tokens = append(out[n-1].Tokens, tok)
			continue
		}
		p.Tokens = []string{tok}
		out = append(out, p)
	}
	return out, rows.Err()
}

// pushHourAllowed: 광고 푸시는 KST 08:00~21:00에만(야간 동의를 받지 않았다).
func pushHourAllowed(now time.Time) bool {
	h := now.In(konoKST).Hour()
	return h >= 8 && h < 21
}

// claimPush: 보내기 전에 기록 행을 먼저 쓴다(보내다 죽으면 그날은 못 받는 쪽). 주는 월 0시 KST부터.
func claimPush(ctx context.Context, db *sql.DB, memberID int64, kind string, now time.Time, title, body string, songID int64) (bool, string, error) {
	day := now.In(konoKST)
	weekStart := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, "", err
	}
	defer tx.Rollback()
	// 작업 두 개가 겹쳐도 같은 회원의 주 개수를 함께 세지 않게.
	if _, err := tx.ExecContext(ctx, `select pg_advisory_xact_lock($1)`, memberID); err != nil {
		return false, "", err
	}
	var week, weekKind, today int
	err = tx.QueryRowContext(ctx, `
		select count(*), count(*) filter (where kind = $2), count(*) filter (where kind = $2 and sent_on = $4::date)
		from notification_history
		where member_id = $1 and kind in ('NEW_SONG', 'PEER_CHART')
		  and sent_on >= $3::date and sent_on < $3::date + 7`,
		memberID, kind, weekStart.Format(time.DateOnly), day.Format(time.DateOnly)).Scan(&week, &weekKind, &today)
	if err != nil {
		return false, "", err
	}
	switch {
	case today > 0:
		return false, "already_today", nil
	case week >= 2:
		return false, "week_full", nil
	case kind == PushNewSong && weekKind > 0:
		return false, "week_new_song", nil
	}
	_, err = tx.ExecContext(ctx, `
		insert into notification_history (member_id, title, body, screen_type, screen_type_id, kind, sent_on)
		values ($1, $2, $3, $4, $5, $6, $7::date)`,
		memberID, title, body, string(SongScreen), songID, kind, day.Format(time.DateOnly))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return false, "already_today", nil
	}
	if err != nil {
		return false, "", err
	}
	return true, "", tx.Commit()
}

type newSong struct {
	ID     int64
	Name   string
	Artist string
	Number int
}

// newSongsByMember: 회원별 좋아하는 가수의 새 곡(최신 발매순). 좋아하는 가수 = 담은 곡 가수 ∪ 2번 이상 누른 곡 가수.
func newSongsByMember(ctx context.Context, db *sql.DB, now time.Time) (map[int64][]newSong, error) {
	// shortcut: artist_name을 그대로 비교해 표기가 다른 같은 가수는 놓친다, 놓치는 게 보이면 별칭 표를 둔다.
	rows, err := db.QueryContext(ctx, `
		with fresh as (
			-- 같은 곡 여러 번호는 하나(가장 작은 id)만
			select distinct on (s.song_name, s.artist_name) s.song_info_id, s.song_name, s.artist_name, s.song_number, s.created_at
			from song_info s
			where s.inserted_at > $1 and s.created_at > $2 and s.deleted_at is null
			  and not ((coalesce(s.is_mr, false) or coalesce(s.is_live, false)) and exists (
				select 1 from song_info o
				where o.song_name = s.song_name and o.artist_name = s.artist_name and o.deleted_at is null
				  and not coalesce(o.is_mr, false) and not coalesce(o.is_live, false)))
			order by s.song_name, s.artist_name, s.song_info_id
		), fav as (
			select kl.member_id, si.artist_name
			from keep_list kl
			join keep_song ks on ks.keep_list_id = kl.keep_list_id and ks.deleted_at is null
			join song_info si on si.song_info_id = ks.song_info_id
			where kl.deleted_at is null
			union
			select a.member_id, si.artist_name
			from member_action a
			join song_info si on si.song_info_id = a.song_info_id
			where a.action_type = 'CLICK' and a.deleted_at is null
			group by a.member_id, si.artist_name
			having count(*) >= 2
		)
		select f.member_id, s.song_info_id, s.song_name, s.artist_name, s.song_number
		from fav f join fresh s on s.artist_name = f.artist_name
		order by f.member_id, s.created_at desc, s.song_info_id`,
		now.Add(-36*time.Hour), now.AddDate(0, 0, -7))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]newSong{}
	for rows.Next() {
		var m int64
		var s newSong
		if err := rows.Scan(&m, &s.ID, &s.Name, &s.Artist, &s.Number); err != nil {
			return nil, err
		}
		out[m] = append(out[m], s)
	}
	return out, rows.Err()
}

// RunNewSongPush: 좋아하는 가수 신곡 알림. 시작 전 DB 실패만 에러로 돌려주고, 회원 하나가 실패해도 나머지는 계속 보낸다.
func RunNewSongPush(ctx context.Context, db *sql.DB, send PushSend, now time.Time, dryRun bool) (PushStats, error) {
	stats := PushStats{Skipped: map[string]int{}}
	if !pushHourAllowed(now) {
		return stats, fmt.Errorf("push not allowed at night (KST %s)", now.In(konoKST).Format("15:04"))
	}
	targets, err := pushTargets(ctx, db)
	if err != nil {
		return stats, err
	}
	songs, err := newSongsByMember(ctx, db, now)
	if err != nil {
		return stats, err
	}
	stats.Targets = len(targets)
	links := map[int64]string{}
	for _, t := range targets {
		list := songs[t.MemberID]
		if len(list) == 0 {
			stats.Skipped["no_song"]++
			continue
		}
		first := list[0]
		title := fmt.Sprintf("(광고) %s 신곡, 이제 TJ에서 불러요", first.Artist)
		if len(list) > 1 {
			title = fmt.Sprintf("(광고) %s 신곡 외 %d곡이 TJ에 나왔어요", first.Artist, len(list)-1)
		}
		body := fmt.Sprintf("'%s' TJ %d번 · 수신거부: 설정 > 노래 알림", first.Name, first.Number)
		if dryRun {
			log.Printf("push dry-run %s: %s / %s", PushNewSong, title, body)
			continue
		}
		link, ok := links[first.ID]
		if !ok {
			if link, err = CreateSongDeepLink(db, first.ID); err != nil {
				log.Printf("push %s: deep link: %v", PushNewSong, err)
				stats.Skipped["error"]++
				continue
			}
			links[first.ID] = link
		}
		claimed, reason, err := claimPush(ctx, db, t.MemberID, PushNewSong, now, title, body, first.ID)
		if err != nil {
			log.Printf("push %s: claim: %v", PushNewSong, err)
			stats.Skipped["error"]++
			continue
		}
		if !claimed {
			stats.Skipped[reason]++
			continue
		}
		data := map[string]string{"screenType": string(SongScreen), "screenId": strconv.FormatInt(first.ID, 10), "deepLink": link, "kind": PushNewSong}
		failed, err := send(ctx, t.Tokens, title, body, data)
		if err != nil {
			log.Printf("push %s: send: %v", PushNewSong, err)
			failed = len(t.Tokens)
		}
		stats.Failed += failed
		if failed < len(t.Tokens) {
			stats.Sent++
		}
	}
	return stats, nil
}

package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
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
	Lang      string // 마지막에 쓴 폰의 언어. 폰마다 달라도 광고는 한 번에 한 문구로 보낸다
	Tokens    []string
}

// pushKindColumn: 회원이 그 종류를 켜 두었는지 적는 member_marketing_consent 열.
var pushKindColumn = map[string]string{PushNewSong: "new_song", PushPeerChart: "peer_chart"}

// pushTargets: 광고 동의 + 그 종류를 끄지 않음 + 켜진 기기 토큰이 있는 살아 있는 회원(샘플 계정 제외).
func pushTargets(ctx context.Context, db *sql.DB, kind string) ([]pushTarget, error) {
	column, ok := pushKindColumn[kind]
	if !ok {
		return nil, fmt.Errorf("unknown push kind %q", kind)
	}
	rows, err := db.QueryContext(ctx, `
		select distinct m.member_id, coalesce(m.gender, ''), coalesce(m.birthyear, 0), t.device_token,
			coalesce((select l.lang from member_device_token l where l.member_id = m.member_id and l.is_activate and l.deleted_at is null
				order by l.updated_at desc, l.member_device_token_id desc limit 1), '')
		from member m
		join member_marketing_consent c on c.member_id = m.member_id and c.agreed and c.`+column+`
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
		if err := rows.Scan(&p.MemberID, &p.Gender, &p.Birthyear, &tok, &p.Lang); err != nil {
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

// pushClock: FirebasePushSend가 만료 시각을 잴 때 쓰는 시계(테스트에서 바꾼다).
var pushClock = time.Now

// pushExpiry: 광고 푸시가 만료되는 시각 = now가 속한 KST 날짜의 21:00. FCM은 못 받은 메시지를 4주까지 들고 있어 밤에 닿을 수 있다.
func pushExpiry(now time.Time) time.Time {
	d := now.In(konoKST)
	return time.Date(d.Year(), d.Month(), d.Day(), 21, 0, 0, 0, konoKST)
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

// newSongsByMember: 회원별 좋아하는 가수의 새 곡(최신 발매순, 발매 전·이미 받은 곡 제외). 좋아하는 가수 = 담은 곡 가수 ∪ 2번 이상 누른 곡 가수.
func newSongsByMember(ctx context.Context, db *sql.DB, now time.Time) (map[int64][]newSong, error) {
	// shortcut: artist_name을 그대로 비교해 표기가 다른 같은 가수는 놓친다, 놓치는 게 보이면 별칭 표를 둔다.
	rows, err := db.QueryContext(ctx, `
		with fresh as (
			-- 같은 곡 여러 번호는 하나(가장 작은 id)만
			select distinct on (s.song_name, s.artist_name) s.song_info_id, s.song_name, s.artist_name, s.song_number, s.created_at
			from song_info s
			where s.inserted_at > $1 and s.created_at > $2 and s.created_at <= $3 and s.deleted_at is null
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
		-- 36시간 창이 주를 넘기면(일→월) 같은 곡이 또 갈 수 있어, 이미 받은 곡은 뺀다.
		where not exists (select 1 from notification_history h
			where h.member_id = f.member_id and h.kind = 'NEW_SONG' and h.screen_type_id = s.song_info_id)
		order by f.member_id, s.created_at desc, s.song_info_id`,
		now.Add(-36*time.Hour), now.AddDate(0, 0, -7), now)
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

// deliverPush: 한 회원에게 딥링크 → 기록(claim) → 발송. 결과는 stats에 쌓고, dry-run은 로그만 남긴다.
func deliverPush(ctx context.Context, db *sql.DB, send PushSend, now time.Time, dryRun bool, kind string,
	t pushTarget, songID int64, title, body string, links map[int64]string, stats *PushStats) {
	if dryRun {
		log.Printf("push dry-run %s: %s / %s", kind, title, body)
		return
	}
	link, ok := links[songID]
	if !ok {
		var err error
		if link, err = CreateSongDeepLink(db, songID); err != nil {
			log.Printf("push %s: deep link: %v", kind, err)
			stats.Skipped["error"]++
			return
		}
		links[songID] = link
	}
	claimed, reason, err := claimPush(ctx, db, t.MemberID, kind, now, title, body, songID)
	if err != nil {
		log.Printf("push %s: claim: %v", kind, err)
		stats.Skipped["error"]++
		return
	}
	if !claimed {
		stats.Skipped[reason]++
		return
	}
	data := map[string]string{"screenType": string(SongScreen), "screenId": strconv.FormatInt(songID, 10), "deepLink": link, "kind": kind}
	failed, err := send(ctx, t.Tokens, title, body, data)
	if err != nil {
		log.Printf("push %s: send: %v", kind, err)
		failed = len(t.Tokens)
	}
	stats.Failed += failed
	if failed < len(t.Tokens) {
		stats.Sent++
	}
}

// RunNewSongPush: 좋아하는 가수 신곡 알림. 시작 전 DB 실패만 에러로 돌려주고, 회원 하나가 실패해도 나머지는 계속 보낸다.
func RunNewSongPush(ctx context.Context, db *sql.DB, send PushSend, now time.Time, dryRun bool) (PushStats, error) {
	stats := PushStats{Skipped: map[string]int{}}
	if !pushHourAllowed(now) {
		return stats, fmt.Errorf("push not allowed at night (KST %s)", now.In(konoKST).Format("15:04"))
	}
	targets, err := pushTargets(ctx, db, PushNewSong)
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
		name, artist, err := songNamesIn(ctx, db, t.Lang, first.ID, first.Name, first.Artist)
		if err != nil {
			log.Printf("push %s: names: %v", PushNewSong, err)
			stats.Skipped["error"]++
			continue
		}
		title := pushIn(t.Lang, "(광고) %s 신곡, 이제 TJ에서 불러요", artist)
		if len(list) > 1 {
			title = pushIn(t.Lang, "(광고) %s 신곡 외 %d곡이 TJ에 나왔어요", artist, len(list)-1)
		}
		body := pushIn(t.Lang, "'%s' TJ %d번 · 수신거부: 설정 > 노래 알림", name, first.Number)
		deliverPush(ctx, db, send, now, dryRun, PushNewSong, t, first.ID, title, body, links, &stats)
	}
	return stats, nil
}

// peerChartKey: 회원이 볼 차트 칸(createUserKey와 같은 경계, 나이는 now의 KST 연도 기준)과 제목에 쓸 이름.
// 성별이나 나이를 모르면 MIXED_ALL, 이름은 빈 값.
func peerChartKey(gender string, birthyear int, now time.Time) (key, label string) {
	age := "ALL"
	if birthyear > 0 {
		age = chartAgeGroup(now.In(konoKST).Year() - birthyear + 1)
	}
	name := map[string]string{"MALE": "남자", "FEMALE": "여자"}[gender]
	if name == "" || age == "ALL" {
		return "MIXED_ALL", ""
	}
	decade := age + "대 "
	if age == "40+" {
		decade = "40대 이상 "
	}
	return gender + "_" + age, decade + name
}

// readChart: 키가 없으면 found=false.
func readChart(ctx context.Context, rdb *redis.Client, key string) (songs []SongStruct, found bool, err error) {
	v, err := rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(v, &songs); err != nil {
		return nil, false, err
	}
	return songs, true, nil
}

// skipSongs: 그 회원이 담았거나 또래 차트로 이미 받은 곡.
func skipSongs(ctx context.Context, db *sql.DB, memberID int64) (map[int64]bool, error) {
	rows, err := db.QueryContext(ctx, `
		select ks.song_info_id
		from keep_list kl
		join keep_song ks on ks.keep_list_id = kl.keep_list_id and ks.deleted_at is null
		where kl.member_id = $1 and kl.deleted_at is null
		union
		select screen_type_id from notification_history
		where member_id = $1 and kind = $2 and screen_type_id is not null`,
		memberID, PushPeerChart)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// RunPeerChartPush: 내 또래 차트 10위 안에서 아직 안 담은 가장 높은 곡. MIXED_ALL 차트가 없으면 아무것도 보내지 않고 에러.
func RunPeerChartPush(ctx context.Context, db *sql.DB, rdb *redis.Client, send PushSend, now time.Time, dryRun bool) (PushStats, error) {
	stats := PushStats{Skipped: map[string]int{}}
	if !pushHourAllowed(now) {
		return stats, fmt.Errorf("push not allowed at night (KST %s)", now.In(konoKST).Format("15:04"))
	}
	base, err := chartKeyBase(now)
	if err != nil {
		return stats, err
	}
	mixed, found, err := readChart(ctx, rdb, base+"_MIXED_ALL")
	if err != nil {
		return stats, err
	}
	if !found {
		return stats, fmt.Errorf("chart %s_MIXED_ALL not found", base)
	}
	targets, err := pushTargets(ctx, db, PushPeerChart)
	if err != nil {
		return stats, err
	}
	stats.Targets = len(targets)
	links := map[int64]string{}
	for _, t := range targets {
		key, label := peerChartKey(t.Gender, t.Birthyear, now)
		chart := mixed
		if key != "MIXED_ALL" {
			own, found, err := readChart(ctx, rdb, base+"_"+key)
			if err != nil {
				log.Printf("push %s: chart: %v", PushPeerChart, err)
				stats.Skipped["error"]++
				continue
			}
			if found {
				chart = own
			} else {
				label = "" // 섞인 차트를 또래 차트라고 광고하지 않는다.
			}
		}
		skip, err := skipSongs(ctx, db, t.MemberID)
		if err != nil {
			log.Printf("push %s: songs: %v", PushPeerChart, err)
			stats.Skipped["error"]++
			continue
		}
		i := slices.IndexFunc(chart, func(s SongStruct) bool {
			return s.Ranking >= 1 && s.Ranking <= 10 && !skip[int64(s.SongInfoID)]
		})
		if i < 0 {
			stats.Skipped["no_song"]++
			continue
		}
		song := chart[i]
		name, _, err := songNamesIn(ctx, db, t.Lang, int64(song.SongInfoID), song.SongName, song.ArtistName)
		if err != nil {
			log.Printf("push %s: names: %v", PushPeerChart, err)
			stats.Skipped["error"]++
			continue
		}
		title := pushIn(t.Lang, "(광고) 싱송생송 노래방 차트 %d위", song.Ranking)
		if label != "" && t.Lang != "" {
			title = pushIn(t.Lang, "(광고) 싱송생송 또래 차트 %d위", song.Ranking)
		} else if label != "" {
			title = fmt.Sprintf("(광고) 싱송생송 %s 차트 %d위", label, song.Ranking)
		}
		body := pushIn(t.Lang, "'%s' · 아직 안 담았어요 · 수신거부: 설정 > 노래 알림", name)
		deliverPush(ctx, db, send, now, dryRun, PushPeerChart, t, int64(song.SongInfoID), title, body, links, &stats)
	}
	return stats, nil
}

// RunPushCommand: `server push newsong|peer [--dry-run]`의 종료 코드. args는 "push" 뒤의 인자.
func RunPushCommand(ctx context.Context, db *sql.DB, rdb *redis.Client, send PushSend, args []string, now time.Time) int {
	dryRun := len(args) == 2 && args[1] == "--dry-run"
	if !(len(args) == 1 || dryRun) || (args[0] != "newsong" && args[0] != "peer") {
		fmt.Fprintln(os.Stderr, "usage: server push newsong|peer [--dry-run]")
		return 2
	}
	mode := args[0]
	if send == nil && !dryRun {
		log.Print("push skipped: firebase is not configured")
		return 0
	}
	var stats PushStats
	var err error
	if mode == "newsong" {
		stats, err = RunNewSongPush(ctx, db, send, now, dryRun)
	} else {
		stats, err = RunPeerChartPush(ctx, db, rdb, send, now, dryRun)
	}
	if err != nil {
		log.Printf("push %s failed: %v", mode, err)
		return 1
	}
	log.Printf("push %s done: %s", mode, stats)
	// 다시 돌려도 안전하니(끝난 회원은 already_today) Job을 실패시켜 경보가 울리게 한다.
	// 전부 실패(인증·권한·FCM 장애)도 에러 없이 끝나므로 여기서 잡는다.
	if stats.Skipped["error"] > 0 || (stats.Sent == 0 && stats.Failed > 0) {
		return 1
	}
	return 0
}

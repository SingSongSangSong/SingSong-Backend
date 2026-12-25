# 재방문 푸시(좋아하는 가수 신곡, 또래 차트) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 서버에 광고 수신 동의를 저장하고, 동의한 회원에게 "좋아하는 가수 신곡"(매일 12:30)과 "또래 차트"(목 18:30) 푸시를 주 2개까지 보낸다.

**Architecture:** Go 서버 바이너리에 `push` 모드를 더해 쿠버네티스 CronJob 두 개로 돌린다(`chart`·`embed`와 같은 틀). 보내기 전에 `notification_history`에 행을 먼저 써서 주 2개·하루 1번을 DB가 지키게 한다. 크롤러는 이번 달 신곡도 받고, 앱은 동의를 서버에 보내고 서버 푸시 누름을 연다.

**Tech Stack:** Go(gin, database/sql, go-redis, firebase messaging), PostgreSQL, Python(TJCrawl, pytest), React Native(TypeScript, jest, notifee, @react-native-firebase/messaging), Helm.

**Spec:** `docs/superpowers/specs/2026-12-25-revisit-push-design.md` (SingSong-Backend, 2026-12-25 승인)

**레포·워크트리:** 네 레포를 건드린다. 각 레포 안 `.claude/worktrees/revisit-push`에 브랜치 `claude/revisit-push`로 만든다(레포 밖 금지). 같은 워크트리에서 구현 에이전트를 병렬로 돌리지 않는다.
- SingSong-Backend (`master`): Task 1–6
- SingSong-TJCrawl (`main`): Task 7
- SingSong-Frontend (`main`): Task 8–10
- my-k8s-platform (`main`): Task 11

## Global Constraints
- 광고 푸시 제목은 맨 앞이 `(광고) `. 내용 끝에 `수신거부: 설정 > 노래 알림`.
- 21~08시(KST)에는 보내지 않는다. 스케줄은 `30 12 * * *`, `30 18 * * 4`, `timeZone: Asia/Seoul`.
- 한 회원당 `kind in ('NEW_SONG','PEER_CHART')` 행은 월요일 0시(KST)부터 한 주에 2개까지, `NEW_SONG`은 한 주에 1개까지, 같은 회원·kind·KST 날짜는 1개.
- 받을 사람: `member_marketing_consent.agreed = true` + 켜진 기기 토큰(`is_activate and deleted_at is null`) + `member.deleted_at is null` + `provider <> 'SAMPLE'`.
- 좋아하는 가수: 그 가수 곡이 삭제 안 된 `keep_song`에 있거나, 그 가수 곡 `member_action.action_type = 'CLICK'`이 2번 이상. 가수 비교는 `artist_name` 그대로.
- 로그에 회원 id·닉네임·토큰을 찍지 않는다. 결과는 한 줄 요약(대상, 보냄, 실패, 건너뛴 이유별 수).
- 새 열은 sqlboiler 모델을 다시 만들지 않는다. 새 열을 읽고 쓰는 곳은 SQL을 직접 쓴다.
- DB 변경은 `docs/sql/2026-12-26-revisit-push.sql`(두 번 돌려도 안전, `set role singsong`) + `schema.sql`. 운영은 이미지 배포 전에 사용자가 SQL을 돌린다.
- 머지는 사용자가 "머지해"라고 할 때만. CronJob은 `pushJob.enabled: false`로 들어간다.

## Review Focus
1. **폰 두 대인 회원**: 켜진 토큰 2개 → `notification_history` 행 1개, 두 폰 모두 받고, 주 2개는 1로 센다. (Task 4 테스트 `TestClaimPushCountsMemberNotDevice`)
2. **Job 재시도**(`backoffLimit: 2`)로 같은 날 두 번 돈다 → 두 번째는 0명. (Task 4 `TestRunNewSongPushTwiceSameDay`)
3. **동의를 끈 회원·탈퇴 회원·게스트** → 대상에서 빠진다. (Task 4 `TestPushTargetsExcludes`)
4. **Redis에 차트 키가 없음**(차트 Job 실패) → 또래 작업은 아무에게도 안 보내고 에러로 끝나 경보가 울린다. (Task 5 `TestRunPeerChartPushNoChart`)
5. **이번 달 1일이라 이번 달 신곡 목록이 비어 있음** → 크롤러가 실패하지 않고 지난달 곡만 넣는다. (Task 7 `test_new_this_month_empty_is_ok`)

---

## SingSong-Backend

### Task 1: 동의 저장 API와 탈퇴 정리

**Files:**
- Create: `docs/sql/2026-12-26-revisit-push.sql`, `internal/handler/marketingConsent.go`, `internal/handler/marketingConsent_test.go`
- Modify: `schema.sql`, `router/router.go:167-176`(member 그룹), `internal/handler/member.go:123`(`Withdraw`)

**Interfaces:**
- Produces: 표 `member_marketing_consent(member_id bigint primary key references member(member_id) on delete cascade, agreed boolean not null, agreed_at timestamptz, updated_at timestamptz not null default now())`. `agreed_at`은 마지막으로 true가 된 시각.
- Produces: `func PutMarketingConsent(db *sql.DB) gin.HandlerFunc` — `PUT /api/v1/member/marketing-consent`, `AuthMiddleware`, body `{"agreed": bool}`(필수), 200 `{"agreed": bool, "agreedAt": string|null}`.

- [ ] **Step 1: 실패하는 테스트** — `TestPutMarketingConsent`: 처음 `{"agreed":true}` → 200, 행 `agreed=true`, `agreed_at` not null. 다시 `{"agreed":false}` → `agreed=false`, `agreed_at`은 그대로. 본문 `{}` → 400. `TestWithdrawDeletesMarketingConsent`: 동의 행이 있는 회원이 `Withdraw` → 행 0개. (헬퍼는 `pkg.NewTestPG`, `addProviderMember`, `pkg.NewTestGinContext` + `c.Set("memberId", id)`)
- [ ] **Step 2: 실패 확인** — `go test ./internal/handler/ -run 'MarketingConsent' -v` → `undefined: PutMarketingConsent`
- [ ] **Step 3: 구현** — SQL 파일과 `schema.sql`에 표 추가. 핸들러는 `insert ... on conflict (member_id) do update`로 `agreed_at = case when excluded.agreed then now() else member_marketing_consent.agreed_at end`. `Withdraw`의 회원 정리 트랜잭션에 `delete from member_marketing_consent where member_id = $1` 한 줄. 라우트 `member.PUT("/marketing-consent", middleware.AuthMiddleware(db), handler.PutMarketingConsent(db))`.
- [ ] **Step 4: 통과 확인** — `go test ./internal/handler/ -run 'MarketingConsent|Withdraw' -v` → PASS
- [ ] **Step 5: 커밋** — `feat(member): 광고 수신 동의를 서버에 저장`

### Task 2: 기기 토큰 정리(로그아웃, 한 폰 여러 회원)

**Files:**
- Modify: `internal/handler/deviceToken.go:14`(`ActivateDeviceToken`), `internal/handler/member.go:109,200`(`WithdrawRequest`, `Logout`), `router/router.go:172`
- Test: `internal/handler/deviceToken_test.go`(새로)

**Interfaces:**
- Produces: `Logout(db *sql.DB, redis *redis.Client)` — 시그니처에 db 추가. 요청 본문에 선택 필드 `deviceToken string`(json `deviceToken`). 있으면 그 회원의 그 토큰 행을 `is_activate = false`.
- Produces: `ActivateDeviceToken`은 켤 때 같은 `device_token`의 **다른 회원** 행을 `is_activate = false`로 바꾼다.

- [ ] **Step 1: 실패하는 테스트** — `TestActivateDeviceTokenTakesOverPhone`: 회원 A·B가 같은 토큰 `t1` → A로 켬, B로 켬 → A 행 false, B 행 true. `TestLogoutTurnsOffDeviceToken`: A가 `t1` 켬, `Logout` 본문 `{"refreshToken":"r","deviceToken":"t1"}` → A의 `t1` false. `deviceToken` 없이 → 토큰은 그대로, 200. (Redis는 `pkg.NewTestRedis(t)`)
- [ ] **Step 2: 실패 확인** — `go test ./internal/handler/ -run 'DeviceToken|Logout' -v` → FAIL
- [ ] **Step 3: 구현** — 두 곳 모두 SQL `update member_device_token set is_activate = false where device_token = $1 and member_id <> $2`(켤 때) / `... where member_id = $1 and device_token = $2`(로그아웃). 로그아웃의 토큰 끄기 실패는 Sentry로 보내고 200은 그대로(로그아웃은 막지 않는다).
- [ ] **Step 4: 통과 확인** — 같은 명령 → PASS. `go build ./...`
- [ ] **Step 5: 커밋** — `fix(push): 로그아웃한 폰과 다른 회원 폰으로 알림이 가지 않게`

### Task 3: 알림 기록에 종류·날짜, 알림함에서 빼기, 곡에 넣은 시각

**Files:**
- Modify: `docs/sql/2026-12-26-revisit-push.sql`, `schema.sql`, `internal/handler/notification.go:496`(`ListNotifications`)
- Test: `internal/handler/notification_test.go`(있으면 추가, 없으면 새로)

**Interfaces:**
- Produces: `notification_history.kind varchar(20)`(null = 기존 알림), `notification_history.sent_on date`, 고유 색인 `notification_history_push_once on notification_history (member_id, kind, sent_on) where kind is not null`.
- Produces: `song_info.inserted_at timestamptz default now()`(기존 행은 null로 둔다: `alter table ... add column if not exists inserted_at timestamptz; alter ... set default now();`).
- Produces: `ListNotifications`는 `kind is null`인 행만 돌려준다.

- [ ] **Step 1: 실패하는 테스트** — `TestListNotificationsHidesPush`: 같은 회원에 `kind` null 행 1개, `kind='NEW_SONG'` 행 1개 → 목록 1개. `TestSongInfoInsertedAtDefault`: `insert into song_info (...)`에 `inserted_at`을 안 넣으면 not null.
- [ ] **Step 2: 실패 확인** — `go test ./internal/handler/ -run 'HidesPush|InsertedAt' -v` → FAIL(열 없음)
- [ ] **Step 3: 구현** — SQL·스키마에 열과 색인. `ListNotifications` 쿼리에 `qm.And("kind is null")`.
- [ ] **Step 4: 통과 확인** — 같은 명령 + `go test ./internal/handler/ -run Notification` → PASS
- [ ] **Step 5: 커밋** — `feat(push): 알림 종류·보낸 날 기록, 광고 알림은 알림함에서 뺌`

### Task 4: 푸시 공통 — 대상, 자리 잡기, 보내기, 신곡 작업

**Files:**
- Create: `internal/handler/revisitPush.go`, `internal/handler/revisitPush_test.go`

**Interfaces:**
- Consumes: Task 1 표, Task 3 열·색인.
- Produces:
  ```go
  const (PushNewSong = "NEW_SONG"; PushPeerChart = "PEER_CHART")
  type PushSend func(ctx context.Context, tokens []string, title, body string, data map[string]string) (failed int, err error)
  type PushStats struct{ Targets, Sent, Failed int; Skipped map[string]int } // String()은 한 줄 요약
  type pushTarget struct{ MemberID int64; Gender string; Birthyear int; Tokens []string }
  func pushTargets(ctx context.Context, db *sql.DB) ([]pushTarget, error)
  func claimPush(ctx context.Context, db *sql.DB, memberID int64, kind string, now time.Time, title, body string, songID int64) (ok bool, reason string, err error)
  func RunNewSongPush(ctx context.Context, db *sql.DB, send PushSend, now time.Time, dryRun bool) (PushStats, error)
  ```
- `claimPush`는 한 트랜잭션에서: 그 주(월 0시 KST~) push 행 수 ≥ 2 → `(false,"week_full")`, kind가 NEW_SONG이고 그 주 NEW_SONG 있음 → `"week_new_song"`, 없으면 `insert ... (kind, sent_on = now의 KST 날짜, screen_type='SONG', screen_type_id=songID, title, body)`; 고유 색인 충돌 → `"already_today"`. dry-run이면 claim하지 않는다.
- `data`는 `{"screenType":"SONG","screenId":"<id>","deepLink":<CreateSongDeepLink(db,id)>,"kind":kind}`.
- 신곡: `inserted_at > now - 36h and created_at > now - 7d`. 같은 `song_name`+`artist_name`에 MR·라이브가 아닌 판이 있으면 MR·라이브 판은 뺀다. 회원별로 좋아하는 가수의 새 곡을 `created_at desc, song_info_id` 순으로 모은다.
- 문구(정확히):
  - 1곡: 제목 `(광고) {가수} 신곡, 이제 TJ에서 불러요`, 내용 `'{곡}' TJ {번호}번 · 수신거부: 설정 > 노래 알림`
  - 2곡 이상: 제목 `(광고) {첫 곡 가수} 신곡 외 {n-1}곡이 TJ에 나왔어요`, 내용은 첫 곡으로 같은 형식. 누르면 첫 곡.

- [ ] **Step 1: 실패하는 테스트** — 가짜 `PushSend`가 받은 호출을 모은다. `addKono`처럼 곡·회원·동의·토큰·담기·클릭을 넣는 작은 헬퍼를 이 테스트 파일에 둔다.
  - `TestPushTargetsExcludes`: 동의 false, 동의 없음, 탈퇴, SAMPLE, 토큰 없음, 토큰 꺼짐 → 빠지고, 동의+토큰 회원만 남는다.
  - `TestFavoriteArtistKeepOrTwoClicks`: 담은 가수 → 받음, 클릭 2번 가수 → 받음, 클릭 1번 가수 → 안 받음.
  - `TestRunNewSongPushCopy`: 새 곡 1개 → 제목 `(광고) 아이브 신곡, 이제 TJ에서 불러요`, 내용 `'REBEL HEART' TJ 12345번 · 수신거부: 설정 > 노래 알림`, `data["kind"]=="NEW_SONG"`. 새 곡 2개 → `(광고) 아이브 신곡 외 1곡이 TJ에 나왔어요`.
  - `TestRunNewSongPushIgnoresOldAndBackfill`: `inserted_at` null, `created_at` 10일 전 → 안 보냄. MR판과 원곡이 같이 들어오면 원곡 하나.
  - `TestClaimPushCountsMemberNotDevice`: 토큰 2개 회원 → `send` 한 번에 토큰 2개, 행 1개.
  - `TestRunNewSongPushTwiceSameDay`: 같은 `now`로 두 번 → 두 번째 `Sent==0`, `Skipped["already_today"]==1`.
  - `TestClaimPushWeekCap`: 그 주 PEER_CHART 2개 있음 → `week_full`. NEW_SONG 1개 있음 → 다음 NEW_SONG `week_new_song`. 다음 주 월요일 → 다시 됨.
  - `TestRunNewSongPushDryRun`: `dryRun=true` → `send` 0번, 행 0개, `Targets`는 셈.
  - `TestRunNewSongPushSendFails`: `send`가 `failed=1` → `Failed==1`, 행은 남는다(다시 안 보냄).
- [ ] **Step 2: 실패 확인** — `go test ./internal/handler/ -run 'Push' -v` → `undefined`
- [ ] **Step 3: 구현** — 위 Interfaces대로. 좋아하는 가수는 SQL 한 번(`keep` union `click having count(*) >= 2`)으로 회원별 집합.
- [ ] **Step 4: 통과 확인** — `go test ./internal/handler/ -run 'Push' -v` → PASS, `go vet ./internal/handler/`
- [ ] **Step 5: 커밋** — `feat(push): 좋아하는 가수 신곡 푸시`

### Task 5: 또래 차트 작업

**Files:**
- Modify: `internal/handler/revisitPush.go`, `internal/handler/revisitPush_test.go`

**Interfaces:**
- Consumes: Task 4 `pushTargets`, `claimPush`, `PushSend`, `PushStats`; 차트 키 `chartKeyBase(now)+"_"+userKey`(값은 `[]V2RedisChartResponse` JSON, `chartScheduler.go`가 씀).
- Produces: `func RunPeerChartPush(ctx context.Context, db *sql.DB, rdb *redis.Client, send PushSend, now time.Time, dryRun bool) (PushStats, error)`, `func peerChartKey(gender string, birthyear int, now time.Time) (key, label string)`.
- `peerChartKey`: `createUserKey(gender, strconv.Itoa(birthyear))`를 쓰되, 성별이 MALE/FEMALE이 아니거나 나이가 ALL이면 `MIXED_ALL`. label: `MALE_20`→`20대 남자`, `FEMALE_30`→`30대 여자`, `MALE_40+`→`40대 이상 남자`, `MIXED_ALL`→`""`.
- 곡: 그 차트 `Ranking` 1~10 중 그 회원 `keep_song`(삭제 안 된)에 없고, 그 회원 `kind='PEER_CHART'` 행의 `screen_type_id`에 없는 첫 곡. 없으면 `Skipped["no_song"]`.
- 문구(정확히): 제목 `(광고) 싱송생송 {label} 차트 {순위}위`(label 빈 값이면 `(광고) 싱송생송 노래방 차트 {순위}위`), 내용 `'{곡}' · 아직 안 담았어요 · 수신거부: 설정 > 노래 알림`.
- 그 회원 칸의 키가 Redis에 없으면 `MIXED_ALL`을 쓰고, `MIXED_ALL`도 없으면 아무것도 보내지 않고 에러를 돌려준다.

- [ ] **Step 1: 실패하는 테스트** — `pkg.NewTestRedis(t)`에 차트 JSON을 넣는다.
  - `TestPeerChartKey`: (`MALE`, 2002, 2026-12-31) → `MALE_20`/`20대 남자`. (`Unknown`, 0) → `MIXED_ALL`/`""`. (`MALE`, 0) → `MIXED_ALL`.
  - `TestRunPeerChartPushPicksUnkept`: 1위를 담은 회원 → 2위, 제목 `(광고) 싱송생송 20대 남자 차트 2위`.
  - `TestRunPeerChartPushNoRepeat`: 지난주 PEER_CHART로 1위 곡을 받았으면 2위.
  - `TestRunPeerChartPushNoChart`: Redis 비어 있음 → `err != nil`, `send` 0번, 행 0개.
  - `TestRunPeerChartPushWeekCap`: 그 주 행 2개 → 안 보냄.
- [ ] **Step 2: 실패 확인** — `go test ./internal/handler/ -run 'PeerChart' -v` → FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4: 통과 확인** — `go test ./internal/handler/ -run 'Push|PeerChart' -v` → PASS
- [ ] **Step 5: 커밋** — `feat(push): 또래 차트 푸시`

### Task 6: `server push` 명령과 Firebase 보내기

**Files:**
- Modify: `main.go:51` 근처(`chart` 모드 옆), `internal/handler/notification.go`
- Test: `internal/handler/revisitPush_test.go`(`TestFirebasePushSendNil`)

**Interfaces:**
- Consumes: Task 4·5 `RunNewSongPush`, `RunPeerChartPush`.
- Produces: `func FirebasePushSend(app *firebase.App) PushSend` — `app == nil`이면 nil을 돌려준다. 메시지 모양은 `SendNotification`의 `MulticastMessage`와 같게(Android high/`default-channel-id`, APNS alert), 500개씩, 실패 수를 센다.
- 명령: `server push newsong [--dry-run]`, `server push peer [--dry-run]`. 그 밖의 인자 → 사용법 출력, `exit 2`.

- [ ] **Step 1: 실패하는 테스트** — `TestFirebasePushSendNil`: `FirebasePushSend(nil) == nil`.
- [ ] **Step 2: 실패 확인** — `go test ./internal/handler/ -run FirebasePushSend` → FAIL
- [ ] **Step 3: 구현** — `main.go`: send가 nil이고 dry-run이 아니면 `log.Print("push skipped: firebase is not configured")` 후 `exit 0`. 끝에 `log.Printf("push %s done: %s", mode, stats)`. 에러면 `exit 1`.
- [ ] **Step 4: 통과 확인** — `go build ./... && go test ./...` → 전부 PASS. 로컬 DB로 `go run . push newsong --dry-run`이 한 줄 요약을 찍는다(로컬 설정이 없으면 건너뛰고 그렇게 적는다).
- [ ] **Step 5: 커밋 + PR** — `feat(push): server push 명령`. PR 본문에 운영 순서(SQL 먼저 → 이미지)와 `--dry-run` 결과를 적는다.

## SingSong-TJCrawl

### Task 7: 이번 달 신곡도 받기

**Files:**
- Modify: `crawl.py:699`(`run_new`)
- Test: `tests/test_modes.py:28`

**Interfaces:**
- Produces: `run_new(conn, tj, today)`가 `searchYm`을 지난달, 이번 달 순으로 두 번 요청하고 두 목록을 합쳐 넣는다. 반환값은 새로 넣은 수.

- [ ] **Step 1: 실패하는 테스트** — `FakeTJ`를 `searchYm`별 본문을 돌려주게 넓힌다.
  - `test_new_asks_for_last_and_this_month`: `date(2027, 1, 15)` → 호출 `searchYm` `["202612", "202701"]`, 두 달 곡 모두 들어감.
  - `test_new_this_month_empty_is_ok`: 이번 달 응답이 빈 목록 → 실패하지 않고 지난달 곡만 넣음.
  - 기존 `test_new_fails_when_every_item_is_dropped`는 "두 달 합쳐 쓸 곡이 0"일 때 실패로 바꾼다.
- [ ] **Step 2: 실패 확인** — `pytest tests/test_modes.py -k new -v` → FAIL
- [ ] **Step 3: 구현** — 빈 달은 건너뛰고, 합친 뒤 쓸 곡이 0이면 지금처럼 `CrawlError`.
- [ ] **Step 4: 통과 확인** — `pytest -q` → 전부 PASS
- [ ] **Step 5: 커밋 + PR** — `feat(new): 이번 달 신곡도 받는다(재방문 푸시용)`

## SingSong-Frontend

### Task 8: 동의 문구 넓히기, 동의를 서버에 보내기

**Files:**
- Modify: `src/components/message/ReminderConsentSheet.tsx`, `src/utils/reminder.ts:51`(`saveConsent`), `src/api/member-api.ts`, `src/constants/api.ts:6` 근처(`API_MEMBER`)
- Test: `__tests__/reminder.test.ts`, `__tests__/reminderSheet.test.tsx`

**Interfaces:**
- Consumes: Task 1 `PUT v1/member/marketing-consent`.
- Produces: `API_MEMBER.MARKETING_CONSENT = 'v1/member/marketing-consent'`, `putMarketingConsent(agreed: boolean): Promise<void>`, `syncConsent(): Promise<void>`(reminder.ts, export).
- 동의 창 문구(정확히): 제목 `좋아하는 가수 신곡, 알려드릴까요?`, 본문 `좋아하는 가수 신곡, 내 또래 차트, 주말에 부를 노래를 앱 알림으로 보내요. 주 4개를 넘지 않아요.` 나머지 줄은 그대로.
- `saveConsent`는 폰에 저장한 뒤 `putMarketingConsent`를 부르고, 실패하면 AsyncStorage `REMINDER_CONSENT_UNSYNCED='1'`. `syncConsent`는 그 표시가 있을 때만 다시 보내고 성공하면 지운다. `refreshReminders` 끝에서 `syncConsent()`를 부른다(앱을 열 때).

- [ ] **Step 1: 실패하는 테스트** — `agreeReminders` → `putMarketingConsent(true)` 한 번. `stopReminders('setting')` → `false`. 서버 실패 → 표시 남음, `syncConsent` 다음 호출에 다시 보내고 표시 지움. 동의 창 스냅샷 대신 위 두 문구가 화면에 있는지.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/reminder.test.ts __tests__/reminderSheet.test.tsx` → FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4: 통과 확인** — `npx jest && npx tsc --noEmit` → PASS
- [ ] **Step 5: 커밋** — `feat(reminder): 광고 수신 동의를 서버에도 저장`

### Task 9: 로그아웃 때 기기 토큰 끄기

**Files:**
- Modify: `src/api/member-api.ts:50`(`postMemberLogout`)
- Test: `__tests__/memberApi.test.ts`(새로)

**Interfaces:**
- Consumes: Task 2 `Logout` 본문 `deviceToken`.
- Produces: `postMemberLogout()`가 `{refreshToken, deviceToken}`을 보낸다. 토큰은 `getFcmToken(getMessaging())`(`useLogin.ts`와 같은 방법). 토큰을 못 얻으면 `deviceToken` 없이 보낸다.

- [ ] **Step 1: 실패하는 테스트** — messaging 목이 `'t1'` → 본문에 `deviceToken: 't1'`. 목이 throw → 본문에 `deviceToken` 없음, 로그아웃은 됨.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/memberApi.test.ts` → FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4: 통과 확인** — `npx jest __tests__/memberApi.test.ts` → PASS
- [ ] **Step 5: 커밋** — `fix(logout): 로그아웃하면 이 폰으로 알림이 가지 않게`

### Task 10: 서버 푸시를 누르면 열고 기록

**Files:**
- Create: `src/utils/pushOpen.ts`
- Modify: `index.js`(이미 `initReminders()`를 부르는 곳 옆)
- Test: `__tests__/pushOpen.test.ts`

**Interfaces:**
- Consumes: Task 4·6의 FCM `data` `{screenType, screenId, deepLink, kind}`.
- Produces: `initPushOpen(): void` — `onNotificationOpenedApp`와 `getInitialNotification`(@react-native-firebase/messaging)에서 `data.deepLink`가 문자열이면 `useDeeplinkStore.setState({deeplink, isDeepLinkReceived: true})`, `amplitude.track('push_open', {kind: data.kind ?? null})`. 같은 `messageId`는 한 번만.

- [ ] **Step 1: 실패하는 테스트** — 열린 메시지 `{messageId:'m1', data:{deepLink:'singsong://song/1', kind:'NEW_SONG'}}` → 딥링크 상태와 `push_open {kind:'NEW_SONG'}`. 같은 `m1`이 두 길로 오면 한 번. `deepLink` 없음 → 아무것도 안 함.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/pushOpen.test.ts` → FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4: 통과 확인** — `npx jest && npx tsc --noEmit && npx eslint src/utils/pushOpen.ts` → PASS
- [ ] **Step 5: 커밋 + PR** — `feat(push): 서버 푸시를 누르면 곡을 열고 kind를 기록`. PR에 "실제 아이폰·안드로이드에서 서버 푸시 누름 확인 필요(notifee `getInitialNotification`과 겹치는지)"를 적는다.

## my-k8s-platform

### Task 11: 푸시 CronJob 두 개(꺼진 채로)

**Files:**
- Create: `argocd-apps/charts/singsong/templates/cronjob-push.yaml`
- Modify: `argocd-apps/charts/singsong/values.yaml`(`chartJob` 아래), `docs/runbooks/singsong-deploy.md`

**Interfaces:**
- Consumes: Task 6 명령 `push newsong`, `push peer`.
- Produces: values
  ```yaml
  pushJob:
    enabled: false   # 앱 동의 버전이 나간 뒤 켠다. 켜기 전에 dry-run 한 번
    newsong: "30 12 * * *"
    peer: "30 18 * * 4"
  ```
  `enabled`일 때만 `{{ .Release.Name }}-push-newsong`, `-push-peer` CronJob. 모양은 `cronjob-chart.yaml`과 같게(`timeZone: Asia/Seoul`, `concurrencyPolicy: Forbid`, `failedJobsHistoryLimit: 3`, `backoffLimit: 2`, `singsong.env`, `singsong.volumes` — Firebase 키 파일이 마운트돼야 한다).

- [ ] **Step 1: 확인** — `helm template t argocd-apps/charts/singsong | grep -c 'push-'` → `0`
- [ ] **Step 2: 구현** — 템플릿과 values. 런북에 "켜기: SQL 적용 확인 → `kubectl create job --from=cronjob/singsong-push-newsong push-dry -- /server push newsong --dry-run`(args는 이미지 엔트리포인트에 맞게) → 로그 한 줄 확인 → `enabled: true`" 단락.
- [ ] **Step 3: 확인** — `helm template t argocd-apps/charts/singsong --set pushJob.enabled=true | grep -A3 'name: t-push-'` → 두 CronJob, schedule `30 12 * * *`, `30 18 * * 4`, args `["push","newsong"]`, `["push","peer"]`.
- [ ] **Step 4: 커밋 + PR** — `singsong: 재방문 푸시 CronJob(꺼진 채로)`

## 출시 순서(작업 아님, 사용자 승인 뒤)
1. 사용자가 운영 DB에 `docs/sql/2026-12-26-revisit-push.sql`을 돌린다.
2. 서버 PR 머지 → 이미지 → my-k8s 태그 갱신. 크롤러 PR 머지 → 크롤러 태그 갱신.
3. Task 11 머지(꺼진 채로).
4. 앱 PR 머지 → 다음 묶음 버전 출시.
5. 동의한 사람이 생기면 dry-run → `pushJob.enabled: true`.

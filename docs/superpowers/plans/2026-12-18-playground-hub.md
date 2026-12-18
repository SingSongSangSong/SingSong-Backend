# 놀이터 허브 구현 계획

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 놀이터 탭을 A형 허브로 바꾸고, 몰라요·노래 뽑기·보관함 바로 담기·탐색 목록형을 넣고, TJ 주간 차트를 `popularity`에 쌓는다.

**Architecture:** 서버는 `member_action`의 `UNKNOWN` 행으로 몰라요를 저장하고, 알아서 추천하는 네 곳에서 뺀다. 노래 뽑기는 서버가 인기 상위 100곡을 주고 앱이 랜덤으로 고른다. 크롤러 `chart` 모드가 매주 `popularity`를 감쇠·누적한다.

**Tech Stack:** Go 1.x + gin + PostgreSQL(pgvector) / React Native(TypeScript, react-query, twrnc) / Python 3 크롤러(psycopg, pytest).

**Spec:** `docs/superpowers/specs/2026-12-18-playground-hub-design.md` (백엔드 레포)

## Global Constraints

- 작업 폴더: 백엔드 `/Users/sunwupark/Downloads/프로젝트/SingSong-Backend/.claude/worktrees/project-revival-deployment-9d2b22`(브랜치 `claude/playground-hub`), 크롤러 `~/Downloads/프로젝트/SingSong-TJCrawl-wt-pop`(브랜치 `claude/chart-popularity`, origin/main에서), 앱 `~/Downloads/singsong-hub`(브랜치 `claude/playground-hub`, origin/main에서).
- 백엔드 테스트는 `go test -p 1`(병렬이면 같은 테스트 DB를 지운다). 테스트 DB URL은 스크래치 env 파일에서 읽고 화면에 내지 않는다.
- 운영 DB·운영 API에 쓰기·시험 요청 금지. 가사 복사 금지. 비밀값 출력 금지.
- 몰라요 `action_type`은 정확히 `'UNKNOWN'`, `action_score`는 `0`.
- 노래 뽑기 인기 순서: `coalesce(tj_score,0) + popularity desc, coalesce(melon_likes,0) desc`. 상위 100곡.
- 장르 키: `all ballad dance hiphop rnb rock trot pop jpop`. 성별 키: `male female any`. 그 밖은 400.
- 크롤러 popularity: 감쇠 `* 0.98`(popularity > 0만), 누적 `least(1, popularity + 0.1 * (101 - rank) / 100)`.
- 앱 글자는 한국어 그대로: "몰라요", "알아요", "+ 담기", "✓ 담았어요", "나온 곡은 무조건 부르기!", "뽑기 돌리기", "다시 뽑기", "보관함에 담기", "조건에 맞는 곡이 없어요".
- 앱 색은 `designatedColor` 상수만 쓴다. 비회원 판단은 `useGuestLogin`.
- 커밋 끝줄: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. 몰라요만 있는 곡이 앱 인기차트(`chartScheduler`)에 실리지 않는다 — 사용자가 적어 점수 0 곡도 실릴 수 있다. (Task 3 테스트)
2. 게스트 토큰(`memberId` 0)이 몰라요 API를 부르면 401, 노래 뽑기는 200. (Task 2·4 테스트)
3. `GET /api/v1/songs/unknown`이 `GET /api/v1/songs/:songId`로 잡히지 않는다. (Task 2 라우트 테스트)
4. 노래 뽑기 `pop`이 J-POP을 포함하지 않는다. MR·라이브는 빠진다. (Task 4 테스트)
5. 크롤러 차트가 실패하면 popularity도 그대로다. (Task 1 테스트)

---

### Task 1: 크롤러 — 차트를 popularity에 쌓기

**Files:**
- Modify: `crawl.py` (`apply_chart`)
- Modify: `docs/superpowers/specs/2026-12-03-crawler-rewrite-design.md` ("`chart` 모드만 `tj_score`를 고친다" → "`tj_score`와 `popularity`")
- Test: `tests/test_db.py`

**Interfaces:** Produces 없음(운영 데이터만).

- [ ] **Step 1: 실패하는 테스트** — `test_chart_accumulates_popularity`: popularity 0.5인 곡 A(차트 1위), 0.2인 곡 B(차트 밖), 0인 곡 C(차트 100위). `apply_chart` 뒤 A = `0.5*0.98 + 0.1` (=0.59), B = `0.2*0.98` (=0.196), C = `0.001`. `test_chart_popularity_capped_at_1`: popularity 0.95 곡이 1위 → 1.0. 기존 `test_chart_fails_on_bad_response_and_keeps_scores`(test_modes.py)에 popularity도 그대로인지 단언 추가.
- [ ] **Step 2: 실행 → 실패** — `.venv/bin/pytest -q tests/test_db.py tests/test_modes.py` (TEST_DATABASE_URL 필요) → FAIL.
- [ ] **Step 3: 구현** — `apply_chart`에서 tj_score 처리 뒤 같은 연결에서 감쇠 UPDATE 한 번 + 차트 곡 executemany. 실패 시 예외가 먼저 나므로 커밋 안 됨.
- [ ] **Step 4: 실행 → 통과** — `.venv/bin/pytest -q` → PASS.
- [ ] **Step 5: 커밋** — `feat(chart): accumulate weekly TJ chart into popularity`.

### Task 2: 서버 — 몰라요 API

**Files:**
- Create: `internal/handler/unknown.go`, `internal/handler/unknown_test.go`
- Modify: `router/router.go` (songs 그룹), `internal/handler/songInfo.go` (`songInfoResponse.IsUnknown`), `router/router_smoke_test.go`(목록 추가)

**Interfaces:**
- Produces: `func unknownSongIDs(ctx context.Context, db *sql.DB, memberID int64) ([]int64, error)` (deleted_at null, 최근 순, memberID<=0이면 빈 슬라이스), `func MarkUnknown(db *sql.DB) gin.HandlerFunc`, `func UnmarkUnknown(db *sql.DB) gin.HandlerFunc`, `func ListUnknown(db *sql.DB) gin.HandlerFunc`.
- 라우트: `POST/DELETE /api/v1/songs/:songId/unknown`, `GET /api/v1/songs/unknown` (모두 `AuthMiddleware`).
- 응답: POST/DELETE → `{"songId": id, "isUnknown": bool}`. GET → `[]ExploreSong`(기존 `fillAiSongs` 재사용, 최대 500).

- [ ] **Step 1: 실패하는 테스트** — `TestUnknownMarkListUnmark`(넣기 두 번 → 행 1개, 목록에 1곡, 빼기 → 목록 0, 다시 빼기 200), `TestUnknownGuest401`(memberId 0 → 세 API 401), `TestUnknownNoSong404`, `TestSongInfoIsUnknown`(곡 상세 `isUnknown` true/false), 라우트 테스트 `GET /api/v1/songs/unknown`이 ListUnknown으로 가는지(router 테스트 파일의 기존 방식).
- [ ] **Step 2: 실행 → 실패** — `go test -p 1 ./internal/handler/ ./router/ -run 'Unknown|Smoke'` → FAIL.
- [ ] **Step 3: 구현** — `sing.go`와 같은 모양(존재 확인 → not exists + insert, `action_score` 0). 회원 행에서 gender·birthyear를 복사하는 것도 같다.
- [ ] **Step 4: 실행 → 통과** — `go test -p 1 ./...` → PASS.
- [ ] **Step 5: 커밋** — `feat(unknown): mark songs as unknown and list them`.

### Task 3: 서버 — 몰라요 곡 빼기

**Files:**
- Modify: `internal/handler/explore.go` (exploreNext, keepListRecommend, Explore의 keepLists), `internal/handler/singNow.go`, `internal/airec/candidates.go` (personalVector), `internal/handler/chartScheduler.go`
- Test: `internal/handler/explore_test.go`, `internal/handler/singNow_test.go`, `internal/airec/*_test.go`(personalVector), `internal/handler/chart*_test.go`

**Interfaces:**
- Consumes: Task 2의 `unknownSongIDs`.
- `SimilarToSet`의 `exclude`에 몰라요 id를 더한다. `RecommendTags` 결과(SingNow, exploreNext의 taste)는 받은 뒤 몰라요 id를 걸러낸다.

- [ ] **Step 1: 실패하는 테스트** — `TestExploreSkipsUnknown`(인기 곡 하나를 UNKNOWN → next에 없음), `TestKeepListRecommendSkipsUnknown`, `TestSingNowSkipsUnknown`, `TestPersonalVectorIgnoresUnknown`(최근 100개를 UNKNOWN으로 채워도 이전 KEEP 신호가 남음), `TestChartSkipsUnknownOnly`(UNKNOWN 행만 있는 곡은 차트 결과에 없음).
- [ ] **Step 2: 실행 → 실패** — `go test -p 1 ./internal/handler/ ./internal/airec/ -run 'Unknown'` → FAIL.
- [ ] **Step 3: 구현** — 위 Interfaces대로. personalVector·chartScheduler 쿼리에 `action_type <> 'UNKNOWN'`.
- [ ] **Step 4: 실행 → 통과** — `go test -p 1 ./...` → PASS.
- [ ] **Step 5: 커밋** — `feat(unknown): keep unknown songs out of recommendations and the chart`.

### Task 4: 서버 — 노래 뽑기 API

**Files:**
- Create: `internal/handler/pick.go`, `internal/handler/pick_test.go`
- Modify: `router/router.go`, `router/router_smoke_test.go`

**Interfaces:**
- Consumes: Task 2의 `unknownSongIDs`.
- Produces: `GET /api/v1/pick?genre=&gender=` (`AuthMiddleware`) → `[]PickSong{Rank int "rank", SongID int64 "songId", SongName "songName", SingerName "singerName", SongNumber int "songNumber", Album "album"}`. 빈 결과는 `[]`(null 아님).
- 장르 조건은 설계 4.3 그대로(파라미터로 넘기는 고정 SQL 조각 맵, 사용자 입력을 SQL에 붙이지 않는다). 기본값 없음 — 빠지면 400.

- [ ] **Step 1: 실패하는 테스트** — `TestPickOrderAndLimit`(tj_score·popularity·melon_likes 섞은 120곡 → 100곡, 순서 맞음, rank 1..100), `TestPickGenreGender`(ballad+female만, `pop`은 "J-POP"·"애니메이션/웹툰, J-POP" 제외하고 "POP, 록/메탈" 포함), `TestPickExcludesMRLiveDeleted`, `TestPickBadParams400`(genre 없음·모르는 값, gender 모르는 값), `TestPickSkipsUnknownForMember`(회원은 빠지고 게스트 memberId 0은 그대로), `TestPickEmptyArray`.
- [ ] **Step 2: 실행 → 실패** — `go test -p 1 ./internal/handler/ -run Pick` → FAIL.
- [ ] **Step 3: 구현** — `sql`에서 상위 `100 + len(unknown)`을 받아 몰라요를 거르고 100곡으로 자른 뒤 rank를 매긴다. swagger 주석은 다른 핸들러 모양대로.
- [ ] **Step 4: 실행 → 통과** — `go test -p 1 ./...` → PASS.
- [ ] **Step 5: 커밋** — `feat(pick): song pick by genre and singer gender from popular songs`.

### Task 5: 앱 — API·훅

**Files:**
- Create: `src/api/unknown-api.ts`, `src/api/pick-api.ts`, `src/hooks/useUnknown.ts`
- Modify: `src/constants/api.ts`, `src/types/*`(PickSong, SongInfo `isUnknown`)
- Test: `__tests__/useUnknown.test.ts`(있는 jest 모양 따름)

**Interfaces:**
- Produces: `postUnknown(songId: number)`, `deleteUnknown(songId: number)`, `getUnknownSongs(): Promise<ExploreSong[]>`, `getPick(genre: PickGenre, gender: PickGender): Promise<PickSong[]>`, `type PickGenre = 'all'|'ballad'|'dance'|'hiphop'|'rnb'|'rock'|'trot'|'pop'|'jpop'`, `type PickGender = 'male'|'female'|'any'`.
- `useUnknown(songId: number, initial: boolean): {unknown: boolean; toggle: () => Promise<void>}` — `useSing`과 같은 낙관적 토글. 성공하면 `['explore']`, `['keepListRecommend']`, `['unknownSongs']` 쿼리 무효화. 게스트면 서버를 부르지 않고 `goLogin()`.

- [ ] **Step 1: 실패하는 테스트** — 토글 성공 시 상태·무효화, 실패 시 되돌림+토스트, 게스트면 API 안 부름.
- [ ] **Step 2: 실행 → 실패** — `npx jest __tests__/useUnknown` → FAIL.
- [ ] **Step 3: 구현.**
- [ ] **Step 4: 실행 → 통과** — `npx tsc --noEmit && npx jest` → PASS(기존 실패가 있으면 기준선과 같은지).
- [ ] **Step 5: 커밋** — `feat(api): unknown songs and song pick api`.

### Task 6: 앱 — 탐색

**Files:**
- Modify: `src/components/card/SingNowCard.tsx`(선택 `onUnknown` → "몰라요" 버튼), `src/screens/search/ExploreSections.tsx`
- Create: `src/components/item/ExploreSongRow.tsx`

**Interfaces:**
- Consumes: Task 5 `useUnknown`.
- `ExploreSongRow({song, onPressSong})`: 커버 54(album 없으면 로고), 제목 16 굵게 한 줄, `가수 · 이유`(이유 노란색), 번호 칩, ✓(useSing), ?(useUnknown). 몰라요가 켜지면 행을 숨긴다.
- `ExploreSections`: '이어서 부르기'는 `SingNowCard` 가로 줄 그대로 + 몰라요(켜지면 카드 숨김). 보관함 줄은 `ExploreSongRow` 3개 + "더 보기 ›"(그 섹션 전부 펼침/접기).

- [ ] **Step 1~5** — 렌더 테스트(보관함 섹션이 3줄+더 보기, 누르면 전부), 실패 확인, 구현, `npx tsc --noEmit && npx jest` 통과, 커밋 `feat(explore): list rows for keep-list sections and unknown button`.

### Task 7: 앱 — 보관함·곡 상세

**Files:**
- Modify: `src/components/module/keep/KeepListRecommend.tsx`(+ 담기), `src/screens/keep/KeepScreen.tsx`(칩 줄 끝 "몰라요 N"), `src/components/module/songDetail/SongInfo2.tsx`(불렀어요 옆 몰라요/알아요), 보관함 스택 내비게이션·타입
- Create: `src/screens/keep/UnknownSongsScreen.tsx`

**Interfaces:**
- Consumes: Task 5.
- "+ 담기": `addKeepListSongs(keepListId, [songId])` → 카드 상태 "✓ 담았어요", 보관함 곡 쿼리 무효화(KeepScreen이 쓰는 키). 실패면 토스트.
- "몰라요 N": `useQuery(['unknownSongs'], getUnknownSongs)` 길이, 0이거나 게스트면 숨김. 누르면 `UnknownSongsScreen`: 목록(번호·제목·가수) + 줄마다 "알아요"(deleteUnknown 후 목록에서 빠짐), 곡 누르면 곡 상세.

- [ ] **Step 1~5** — 테스트(담기 성공·실패, 몰라요 칩 숨김 조건), 실패 확인, 구현, `npx tsc --noEmit && npx jest` 통과, 커밋 `feat(keep): add from recommendations, unknown songs list`.

### Task 8: 앱 — 노래 뽑기 화면

**Files:**
- Create: `src/screens/playground/SongPickScreen.tsx`, `src/utils/pick.ts`
- Modify: 놀이터 스택 내비게이션·타입(`PLAYGROUND_SONG_PICK`)
- Test: `__tests__/pick.test.ts`

**Interfaces:**
- Consumes: Task 5 `getPick`, `postUnknown`, 기존 `KeepPickerSheet`.
- `nextPick(pool: PickSong[], seen: Set<number>, rand: () => number): PickSong | null` — seen 아닌 곡 중 랜덤, 다 봤으면 seen을 비우고 다시. pool 비면 null.
- 화면: 장르 칩 9개 → 성별 칩 3개 → "뽑기 돌리기". 조건이 바뀌면 `getPick` 다시. 돌리면 약 1.2초 제목 넘김(Animated, 또는 setInterval로 후보 제목 교체) 뒤 결과 카드("[N]위 당첨", 커버, 제목, 가수, TJ 번호 크게). 버튼: 다시 뽑기 · 몰라요(게스트면 로그인, 아니면 postUnknown + pool에서 제거 + 바로 다시) · 보관함에 담기(KeepPickerSheet, 게스트면 로그인). 빈 pool이면 "조건에 맞는 곡이 없어요".

- [ ] **Step 1~5** — `nextPick` 테스트(seen 제외, 다 보면 재시작, 빈 pool null), 실패 확인, 구현, `npx tsc --noEmit && npx jest` 통과, 커밋 `feat(playground): song pick screen`.

### Task 9: 앱 — 놀이터 A형 + 커뮤니티 화면 + 코노 지도

**Files:**
- Modify: `src/screens/playground/PlaygroundScreen.tsx`, `src/components/module/PlaygroundGameCards.tsx`(필요하면 나눔), 놀이터 스택(`PLAYGROUND_COMMUNITY`)
- Create: `src/screens/playground/CommunityScreen.tsx`, `src/utils/map.ts`

**Interfaces:**
- Consumes: Task 8 화면 이름, 기존 `getQuizToday`·`getWorldcupThemes`·글 목록 API.
- `mapSearchUrl(app: 'kakao'|'naver'): string` → `https://map.kakao.com/link/search/%EC%BD%94%EC%9D%B8%EB%85%B8%EB%9E%98%EB%B0%A9` / `https://map.naver.com/p/search/%EC%BD%94%EC%9D%B8%EB%85%B8%EB%9E%98%EB%B0%A9`. 시트(기존 시트 컴포넌트 또는 `Alert` 버튼 두 개)에서 고르면 `Linking.openURL`.
- 놀이터 화면: 설계 6.1 순서. 커뮤니티 칸은 글 목록 API 첫 3개 + "전체 보기 ›" → `CommunityScreen`(지금 PlaygroundScreen의 PostList·빈 상태·글쓰기 버튼을 그대로 옮김). 퀴즈·월드컵 카드 상태 처리(404 숨김, 503 문구)는 지금 코드 그대로.

- [ ] **Step 1~5** — `mapSearchUrl` 테스트와 놀이터 렌더 테스트(섹션 순서, 커뮤니티 3개), 실패 확인, 구현, `npx tsc --noEmit && npx jest` 통과, 커밋 `feat(playground): hub layout, community screen, coin noraebang map`.

### Task 10: 마무리 확인

- [ ] 백엔드 `go test -p 1 ./...` 전체, 크롤러 `pytest -q` 전체, 앱 `npx tsc --noEmit && npx jest` 전체.
- [ ] 앱 시뮬레이터(로컬 서버 또는 운영 읽기 API)에서 놀이터·뽑기·탐색·보관함 화면 스크린샷 확인.
- [ ] PR 세 개(크롤러, 백엔드, 앱). 머지·배포·버전 올리기는 사용자가 "머지해"라고 한 뒤.

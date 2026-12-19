# 이번 주 플리 + 놀이터 3칸 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 운영 DB에 넣은 상황별 플리를 매주 공개하고, 놀이터를 "이번 주 플리 · 노래방에서 놀기 · 자랑하기" 세 칸으로 바꾼다.

**Architecture:** 백엔드에 표 2개(`weekly_playlist`, `weekly_playlist_song`)와 조회 API 2개(`internal/game/playlist.go` + `internal/handler/playlist.go`). 앱은 #79 브랜치에서 `PlaygroundGameCards`를 세 칸으로 다시 짜고 `PlaylistDetailScreen`을 새로 만든다. 담기는 기존 keep-lists API 조합.

**Tech Stack:** Go/gin/Postgres(`pkg.NewTestPG`), React Native/twrnc/react-query/react-test-renderer.

**Spec:** SingSong-Backend `docs/superpowers/specs/2026-12-19-weekly-playlist-design.md`

## Global Constraints

- 기존 API·표 변경 없음. 새 표는 `create table if not exists`.
- 공개 = `publish_on <= game.KSTDate(now)`. `title varchar(20)`.
- 목록 최신순 최대 12개, 표지 = position 앞쪽 곡 중 `album like 'http%'` 최대 4개, 지워진 곡(`deleted_at`) 제외.
- 새 GET API는 로그인 미들웨어 없음(`/api/v1/playlists/weekly`, `/api/v1/playlists/weekly/:id`).
- 앱 버튼 색은 ACCENT/ON_ACCENT만. 라이트·다크 대비 ≥ 4.5.
- 백엔드 테스트 DB는 전용 임시 컨테이너만(`singsong-pg*`, `singsong-pgvector` 금지).

## Review Focus

1. KST 월요일 0시 경계: UTC 일요일 15:00 직전·직후 → 직후에만 새 플리가 목록 첫째.
2. 미래 플리 id로 상세 요청 → 404(존재 노출 안 함).
3. 플리 곡이 전부 지워짐 → 목록에서 `songCount` 0, 상세 빈 목록; 앱은 0곡 카드를 숨긴다.
4. 담기 중 `addKeepListSongs` 실패 → 만든 리스트 삭제 후 오류 토스트.
5. 리스트 30개 가득(400 "limit reached") → "보관함 리스트가 가득 찼어요".

---

### Task 1: 백엔드 표 + 조회 함수 + API

**Files:**
- Modify: `schema.sql` (끝에 표 2개, 설계 문서의 SQL 그대로)
- Create: `internal/game/playlist.go`, `internal/game/playlist_test.go`
- Create: `internal/handler/playlist.go`, `internal/handler/playlist_test.go`
- Modify: `router/router.go` (그룹 `/api/v1/playlists`), `router/router_smoke_test.go`(라우트 존재)

**Interfaces (Produces):**
- `type PlaylistSummary struct {PlaylistID int64 "playlistId"; Title string "title"; Description string "description"; PublishOn string "publishOn" /*YYYY-MM-DD*/; SongCount int "songCount"; Covers []string "covers"}`
- `type PlaylistSong struct {SongID int64 "songId"; Title, Artist, Album string; SongNumber int "songNumber"}`
- `type PlaylistDetail struct {PlaylistID, Title, Description, PublishOn; Songs []PlaylistSong "songs"}`
- `func WeeklyPlaylists(ctx, db, today string) ([]PlaylistSummary, error)` (`today` = KSTDate)
- `func WeeklyPlaylist(ctx, db, id int64, today string) (PlaylistDetail, error)` — 없음/미공개 → `ErrPlaylistNotFound`
- `handler.WeeklyPlaylists(db, now func() time.Time)`, `handler.WeeklyPlaylist(db, now)`; 잘못된 id·없음 → 404, DB 오류 → `quizFail`.

- [ ] Step 1: `playlist_test.go`(game) — `TestWeeklyPlaylists`: 3개(publish 12-14, 12-21, 12-28) 넣고 today=12-21 → 2개, 첫째 12-21; 13개 넣으면 12개; 곡 5개 중 1개 album 비http·1개 deleted → covers 3개, songCount 4. `TestWeeklyPlaylist`: position 순, deleted 제외, 미래 id → `ErrPlaylistNotFound`, 없는 id → 같은 오류.
- [ ] Step 2: 임시 PG로 실행 → FAIL(undefined).
- [ ] Step 3: 구현(목록은 표지·곡수를 플리마다 쿼리해도 됨 — 최대 12개).
- [ ] Step 4: handler 테스트 — 경계: now=2026-12-20 14:59 UTC면 12-14가 첫째, 15:00 UTC면 12-21이 첫째; `:id`=abc → 404; 미래 → 404. 라우터 smoke에 두 경로.
- [ ] Step 5: `go test -p 1 ./...` PASS, `go vet ./...`. Commit `feat(playlist): weekly playlist tables and read API`.

### Task 2: 앱 — 놀이터 3칸 + 플리 상세 + 담기

**Files:**
- Modify: `src/constants/api.ts` (`API_PLAYLIST.WEEKLY`, `API_PLAYLIST.ONE(id)`), `src/types/game.ts` (`WeeklyPlaylist`, `WeeklyPlaylistDetail`), `src/api/game-api.ts` (`getWeeklyPlaylists`, `getWeeklyPlaylist`)
- Modify: `src/components/module/PlaygroundGameCards.tsx` (전체 재작성), `src/constants/navigations.ts` (`PLAYGROUND_PLAYLIST: '_PlaygroundPlaylist'`), `src/types/navigation.ts` (`{playlistId: number}`), `src/navigations/stack/PlaygroundStackNavigator.tsx`
- Create: `src/screens/playground/PlaylistScreen.tsx`, `src/utils/playlist.ts` (`playlistShareText`, `importPlaylist`)
- Test: `__tests__/playgroundScreen.test.tsx`, `__tests__/game.test.tsx`, Create `__tests__/playlistScreen.test.tsx`

**Interfaces:**
- `importPlaylist(title: string, songIds: number[]): Promise<'ok' | 'full'>` — `createKeepList(title)` → `addKeepListSongs(id, songIds)`; add 실패면 `deleteKeepList(id)` 후 throw; create가 400이고 메시지에 `limit` → `'full'`. 성공 시 `queryClient.invalidateQueries({queryKey:['keepLists']})`.
- `playlistShareText(title, songs)`: `🎤 ${title}\n` + 앞 5곡 `${title} – ${artist} (TJ ${songNumber})` 줄 + `STORE_LINK`.

- [ ] Step 1: 테스트 먼저 — 놀이터: 순서 '이번 주 플리' < 카드 제목 < '노래방에서 놀기' < '노래 뽑기' < '최애 월드컵' < '노래 퀴즈' < '내 노래방 카드 만들고 자랑하기' < '커뮤니티'; 플리 0개/오류/404 → '이번 주 플리' 없음; songCount 0 카드 숨김; 카드 누름 → push('_PlaygroundPlaylist',{playlistId}); 월드컵 칸 → '_PlaygroundWorldcupThemes'; 자랑하기 → '_PlaygroundMyCard'; '레버 돌리기'·'로그인하고 도장 받기' 없음; 라이트·다크 대비(카드 제목, 칸 제목, 섹션 제목 vs BG/SURFACE). 플리 화면: 곡 순서 표시, 담기 성공 → '담았어요'·버튼 비활성, 두 번 눌러도 createKeepList 1번, full → '보관함 리스트가 가득 찼어요', add 실패 → deleteKeepList 호출, 게스트 → goLogin, 공유 → Share.share에 `playlistShareText` 결과. `playlistShareText` 단위 테스트.
- [ ] Step 2: `npx jest` 해당 파일 → FAIL.
- [ ] Step 3: 구현. 곡 줄은 누를 수 없음(아래 Ruling). 공유는 RN `Share.share({message})`(QuizResultScreen과 같음).
- [ ] Step 4: 해당 테스트 PASS → `npx jest` 전체, `npx tsc --noEmit`, eslint.
- [ ] Step 5: Commit `feat(playground): three sections with weekly playlist and import to keep list`.

Ruling(계획 작성 시): 설계의 "곡 줄 누르면 곡 상세"는 뺀다 — 놀이터 스택에 곡 상세가 없고 다른 스택 곡 상세는 `melonLink·isMr·isLive`가 필요해 API를 넓혀야 함. 필요하면 다음에.

### Task 3: 첫 4주 플리 초안

- [ ] 운영 DB 읽기 전용으로 후보 곡 조회(태그 열 `rainy`, `office`, `ssum`, `breakup` 등 + 웹 참고). 각 플리 10~15곡, TJ 번호 있는 곡만.
- [ ] `docs/playlists/2026-12-21-*.sql` … `2027-01-11-*.sql` 4개: 한 트랜잭션, `insert into weekly_playlist … returning` + `weekly_playlist_song` insert, 곡 제목 주석. Commit. 운영 실행은 사용자 확인 뒤.

### Task 4: 확인과 PR

- [ ] 최종 리뷰(새 리뷰어), 시뮬레이터(Metro + 기존 설치 앱, 새 API는 로컬 서버 없으면 섹션 숨김 확인), PR #293·#79 본문 갱신.

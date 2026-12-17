# 보관함 여러 개 + 탐색 탭 + 불렀어요 (㉰) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 회원이 보관함을 여러 개 갖고, "불렀어요"를 기록하고, 탐색 탭에서 "이어서 부를 곡"·보관함별 비슷한 곡을 받는다. 옛 앱의 `v1/keep`·`v2/keep`은 기본 보관함으로 지금처럼 동작한다.

**Architecture:** 서버는 기본 보관함 함수 하나로 `.One()` 가정을 없애고, 새 핸들러 파일(`keepList.go`·`sing.go`·`explore.go`)과 `airec/similar.go`(`SimilarToSet`)를 더한다. 스키마 변경 없음(`member_action.action_type='SING'`). 앱은 새 API 함수·보관함 고르기 시트·탐색 화면을 더하고 보관 호출 지점을 한 헬퍼로 모은다.

**Tech Stack:** Go(gin, sqlboiler, database/sql+pgx, pgvector), PostgreSQL; React Native 0.88(TypeScript, zustand, react-query, twrnc, jest).

**Spec:** `docs/superpowers/specs/2026-12-17-testflight-feedback-design.md` — "㉰ 보관함 여러 개 + 탐색 탭 + 불렀어요"

## Global Constraints

- 옛 앱 호환: 기존 API 응답 모양·동작을 바꾸지 않는다(새 필드 추가만). `v1/keep` POST/DELETE/GET, `v2/keep` GET은 기본 보관함 기준.
- 기본 보관함 = 회원의 `deleted_at is null`인 `keep_list` 중 `keep_list_id`가 가장 작은 것. 없으면 만든다(이름 `<닉네임>의 플레이리스트`, 가입 때와 같음).
- 보관 여부(`isKeep`)는 어느 보관함이든(`keep_list.deleted_at is null` 그리고 `keep_song.deleted_at is null`) 들어 있으면 true.
- 남의 보관함·지운 보관함 id → 404. 기본 보관함은 못 지움(400). 보관함 이름은 앞뒤 공백 제거 후 1~20자(rune). 회원당 보관함 최대 30개. 보관함당 곡 수 상한은 두지 않음(옛 API에도 없음).
- 불렀어요: `member_action` `action_type='SING'`, `action_score=3`. 같은 곡을 6시간 안에 다시 누르면 새 줄을 만들지 않는다. 취소 = 최근 6시간의 그 곡 `SING` 줄 soft delete. "오늘 부른 곡" = 최근 6시간 `SING`.
- `airec` 기존 파일은 고치지 않는다(㉯ 몫) — 새 파일 `internal/airec/similar.go`만. 성별 필터(`Pref.SingGender`)는 ㉯ 서버 머지 뒤 rebase해서 연결; 그 전에는 `shortcut:` 주석 자리만.
- 탐색 API는 빈 결과 금지(데이터 없는 새 사용자도 `next`가 채워짐). 목표 1초 안팎.
- 새 의존성 없음. 공개 레포: 비밀값·운영 데이터 없음.
- 앱: `HomeScreen`·`AiLlmScreen`(㉮), `PreferenceSheet`·`SingNowModule`(㉯)은 고치지 않는다. 재사용하는 카드에는 새 props만.
- 테스트(서버): `TEST_DATABASE_URL`(로컬 docker `singsong-pgvector` 55435의 전용 DB `keep_explore_test` — 다른 세션과 스키마 drop 충돌 방지), `go test -p 1 ./internal/...`. 앱: `npx jest`, `npx tsc --noEmit`.

## API 계약 (서버·앱 공통)

모든 응답은 기존 `pkg.BaseResponse` 봉투(`{message, data}`). 모두 `AuthMiddleware`.

| 메서드·경로 | 요청 | `data` |
|---|---|---|
| `GET /api/v1/keep-lists` | — | `[KeepListItem]` (`keepListId` 오름차순, 첫 줄이 기본) |
| `POST /api/v1/keep-lists` | `{name}` | `KeepListItem` |
| `PATCH /api/v1/keep-lists/:keepListId` | `{name}` | `KeepListItem` |
| `DELETE /api/v1/keep-lists/:keepListId` | — | `null` |
| `GET /api/v1/keep-lists/:keepListId/songs?filter=recent\|old\|alphabet&cursor&size` | — | `{songs:[PlaylistAddResponse], lastCursor}` (`v2/keep`과 같은 모양) |
| `POST /api/v1/keep-lists/:keepListId/songs` | `{songIds:[int]}` | `null` |
| `DELETE /api/v1/keep-lists/:keepListId/songs` | `{songIds:[int]}` | `null` |
| `GET /api/v1/keep-lists/:keepListId/recommend` | — | `{songs:[ExploreSong]}` (20곡) |
| `GET /api/v1/songs/:songId/keep-lists` | — | `{keepListIds:[int]}` |
| `POST /api/v1/songs/:songId/sing` | — | `{songId, isSungToday:true}` |
| `DELETE /api/v1/songs/:songId/sing` | — | `{songId, isSungToday:false}` |
| `GET /api/v1/explore` | — | `{sungToday:[ExploreSong], seedKind, next:[ExploreSong], keepLists:[{keepListId,name,songs:[ExploreSong]}]}` |
| `GET /api/v1/songs/:songId` (기존) | — | 기존 필드 + `isSungToday` |

- `KeepListItem` = `{keepListId:int, name:string, songCount:int, covers:[string] (최근 곡 album 최대 4개), isDefault:bool}`
- `ExploreSong` = 기존 `AiSongResponse` 필드(`songNumber, songName, singerName, songId, album, isMr, isLive, melonLink, isKeep, keepCount, commentCount, lyricsYoutubeLink, tjYoutubeLink, lyricsVideoId, tjVideoId, reasons`) + `isSungToday:bool`
- `seedKind` ∈ `sung|recent|taste|popular`. `next` ≤ 20곡, 보관함 줄은 곡 3곡 이상인 보관함 최대 5개, 줄마다 ≤ 10곡.

## Review Focus

1. 옛 앱 회원의 보관함이 0개(가입 고루틴 실패) → `v1/keep` POST가 보관함을 만들고 성공해야 한다(지금은 500). — Task S1 테스트.
2. 운영에 이미 지운 보관함이 있으면 다음으로 작은 것이 기본이 된다. — Task S1 테스트.
3. 같은 곡을 두 보관함에 넣고 한 곳에서 빼도 `isKeep`은 true, 두 곳 다 빼면 false. — Task S2 테스트.
4. 씨앗 곡에 임베딩이 하나도 없는 새 사용자 → `SimilarToSet`이 빈 목록을 주면 안 된다. — Task S4 테스트.
5. 앱에서 보관함 화면 안 편집·추가가 기본 보관함이 아니라 고른 보관함에 적용. — Task A3 테스트.

---

## 서버 (이 worktree, `master` 대상 PR)

### Task S1: 기본 보관함 함수 + `.One()` 교체 + isKeep 보강

**Files:**
- Create: `internal/handler/keepList.go`, `internal/handler/keepList_test.go`
- Modify: `internal/handler/playlist.go`(3곳), `playlistV2.go`, `searchV2.go`(4곳), `refreshRecommendation.go`, `songInfo.go`, `newSong.go`

**Interfaces:**
- Produces:
  - `func defaultKeepList(ctx context.Context, db *sql.DB, memberID int64) (int64, error)` — 가장 작은 살아 있는 `keep_list_id`; 없으면 `insert ... select coalesce(nickname,'')||'의 플레이리스트' from member` 후 그 id. `// shortcut:` 주석: 동시 첫 요청이면 보관함 둘이 생길 수 있음(둘 다 비어 있고 기본은 작은 쪽이라 무해).
  - `func keptSongSet(ctx context.Context, db *sql.DB, memberID int64) (map[int64]bool, error)` — 회원의 살아 있는 보관함 안 살아 있는 곡 id 집합.
  - `func keepSongsPage(c *gin.Context, db *sql.DB, keepListID int64)` — `GetSongsFromPlaylistV2`의 필터·커서·쿼리·응답 부분을 그대로 뺀 것(S2 재사용).
- `playlist.go` 3곳·`playlistV2.go`는 `defaultKeepList`. `searchV2.go` 4곳·`refreshRecommendation.go`의 `KeepLists(...).One()` + `KeepSongs(...)`는 `keptSongSet`으로(이 곳들은 isKeep 표시용 — 지운 keep_song이 보관으로 보이던 것도 같이 고쳐짐). `songInfo.go`·`newSong.go`의 `KeepLists(member_id)`에 `deleted_at IS NULL`, `newSong.go` keep_song 조회에도 `deleted_at IS NULL`.

- [ ] **Step 1: 실패 테스트** (`keepList_test.go`, `pkg.NewTestPG`, `addTestMember` 재사용, 곡은 `insert into song_info` 직접, 핸들러는 `pkg.NewTestGinContext` + `c.Set("memberId", id)`)
  - `TestOldKeepUsesSmallestLiveList`: 보관함 A(id 작음)·B 만들고 `AddSongsToKeep` body `{"songId":[s1]}` → A에만 s1. A를 `deleted_at=now()`로 지운 뒤 POST s2 → B에 s2. `GetSongsFromPlaylistV2`(filter recent) 응답 `songs`가 B의 곡만.
  - `TestOldKeepCreatesListWhenNone`: 보관함 0개 회원 → POST `{"songId":[s1]}` 200, `keep_list` 1줄(이름 `…의 플레이리스트`), GET `v1/keep` 응답에 s1.
  - `TestOldKeepDeleteOnlyDefault`: A·B 둘 다 s1 → `DeleteSongsFromKeep` `{"songIds":[s1]}` → A에서만 빠짐, B 그대로.
  - `TestKeptSongSetIgnoresDeleted`: 지운 보관함의 곡·지운 keep_song은 `keptSongSet`에 없음.
- [ ] **Step 2: 실패 확인** `go test -p 1 ./internal/handler -run 'OldKeep|KeptSongSet'`
- [ ] **Step 3: 구현** (위 Interfaces)
- [ ] **Step 4: 통과 확인** + `go build ./... && go vet ./internal/handler`
- [ ] **Step 5: Commit** `feat(keep): default keep list for old keep APIs, isKeep ignores deleted lists`

### Task S2: 보관함 API

**Files:**
- Modify: `internal/handler/keepList.go`, `internal/handler/keepList_test.go`, `router/router.go`

**Interfaces:**
- Consumes: `defaultKeepList`, `keepSongsPage`, `keptSongSet`, `logMemberAction`.
- Produces (handler): `ListKeepLists(db)`, `CreateKeepList(db)`, `RenameKeepList(db)`, `DeleteKeepList(db)`, `GetKeepListSongs(db)`, `AddKeepListSongs(db)`, `RemoveKeepListSongs(db)`, `SongKeepLists(db)`; 내부 `func ownKeepList(ctx context.Context, db *sql.DB, memberID, keepListID int64) (isDefault bool, err error)` — 없거나 남의 것·지운 것이면 `sql.ErrNoRows` → 핸들러가 404. 라우트는 API 계약 표대로(`/api/v1/keep-lists` 그룹 + 기존 `songs` 그룹에 `/:songId/keep-lists`).
- `ListKeepLists`는 먼저 `defaultKeepList`를 불러 0개인 회원도 기본 하나를 본다. `AddKeepListSongs`는 이미 있는 곡은 건너뛰고 없는 `songId`는 400(아무것도 안 넣음), 새로 넣은 곡만 `KEEP` 2점 기록(고루틴, 기존과 같음). `DeleteKeepList`는 보관함과 그 곡들을 한 트랜잭션에서 soft delete.

- [ ] **Step 1: 실패 테스트**
  - `TestKeepListCRUD`: 목록 → 기본 1개(`isDefault` true). 만들기 `{"name":"  회식  "}` → 이름 `회식`. 이름 `""`/21자 → 400. 이름 바꾸기 → 목록에 반영. 기본 삭제 → 400. 새 보관함 삭제 → 목록에서 빠지고 그 `keep_song`들 `deleted_at` 채워짐.
  - `TestKeepListLimit30`: 30개 있을 때 만들기 → 400.
  - `TestKeepListOthers404`: 다른 회원 보관함 id로 이름 바꾸기·지우기·곡 목록·넣기·빼기 → 모두 404.
  - `TestKeepListSongsMultiList`: s1을 A·B에 넣음 → `SongKeepLists(s1)` = `[A,B]`; `GetKeepListSongs(B)` = `[s1]`; 목록의 B `songCount` 1, `covers` 1개; A에서 빼도 `keptSongSet`에 s1 있음; B에서도 빼면 없음; 같은 곡 두 번 넣어도 B에 1줄.
- [ ] **Step 2: 실패 확인** `go test -p 1 ./internal/handler -run KeepList`
- [ ] **Step 3: 구현 + 라우트**
- [ ] **Step 4: 통과 확인**
- [ ] **Step 5: Commit** `feat(keep): multiple keep lists API`

### Task S3: 불렀어요

**Files:**
- Create: `internal/handler/sing.go`, `internal/handler/sing_test.go`
- Modify: `internal/handler/songInfo.go`(`IsSungToday bool \`json:"isSungToday"\``), `router/router.go`

**Interfaces:**
- Produces: `SingSong(db)`, `UnsingSong(db)`; `func sungToday(ctx context.Context, db *sql.DB, memberID int64) ([]int64, error)` — 최근 6시간 살아 있는 `SING` 곡 id, 마지막으로 부른 순(최근 먼저), 중복 없음. 6시간은 상수 하나(SQL `interval '6 hours'`).
- `SingSong`: 곡 없으면 404; 6시간 안 살아 있는 `SING` 있으면 넣지 않음; 아니면 회원 gender·birthyear로 `member_action` 동기 insert(점수 3).

- [ ] **Step 1: 실패 테스트**
  - `TestSingTwiceWithin6hIsOne`: POST 두 번 → `SING` 1줄, 점수 3.
  - `TestSingAfter6hAddsNew`: 7시간 전 `SING` 줄이 있을 때 POST → 2줄, `sungToday`는 그 곡 1개.
  - `TestUnsing`: POST 후 DELETE → `sungToday` 빈 목록, 줄은 `deleted_at` 채워짐. 다시 POST → 1곡.
  - `TestSingUnknownSong404`.
  - `TestSongInfoIsSungToday`: `GetSongInfo` 응답 `isSungToday` false → POST 후 true.
- [ ] **Step 2: 실패 확인** `go test -p 1 ./internal/handler -run 'Sing|IsSungToday'`
- [ ] **Step 3: 구현 + 라우트**
- [ ] **Step 4: 통과 확인**
- [ ] **Step 5: Commit** `feat(sing): I-sang-this action with 6h window`

### Task S4: `airec.SimilarToSet`

**Files:**
- Create: `internal/airec/similar.go`, `internal/airec/similar_test.go`

**Interfaces:**
- Consumes (기존, 고치지 않음): `pool`, `scan`, `mrLive`, `semLimit`, `addConditionCandidates`, `scorePool`, `Select`, `DedupeKey`, `tagSelect`, `Query`.
- Produces: `func SimilarToSet(ctx context.Context, d Deps, u User, seeds, exclude []int64, n int) ([]Scored, error)`

순서:
1. 씨앗 곡의 `song_name, artist_name, genre, artist_gender, tags`를 한 번에 읽는다(제외용 DedupeKey, 대체 조건용).
2. 씨앗 중 임베딩 있는 곡이 있으면: 씨앗 임베딩 평균(`avg(embedding)`을 스칼라 부분질의로 — `addSeedCandidates`의 `seedVec`처럼 HNSW를 타게)과 가까운 `semLimit`곡을 `Sim`으로 후보에 넣는다(MR·라이브 제외 = `mrLive` 인자 false,false).
3. 씨앗·`exclude` id, 씨앗 DedupeKey와 같은 곡을 후보에서 뺀다(DedupeKey 비교는 enrich 뒤 `Scored`에서).
4. 남은 후보가 `n`보다 적으면 대체 조건 `Query`(씨앗에서 가장 흔한 장르 조각 하나 → `Genres`, 가장 흔한 태그 하나(`high`/`low` 제외) → `Tags`, 가장 흔한 성별이 남성/여성이면 `Gender` `male`/`female`)로 `addConditionCandidates`. 씨앗이 없으면 빈 `Query`(= 인기곡 순).
5. `scorePool(ctx, d, u, q, p)` → 3의 제외 → `Select(scored, n, d.Rand, nil)`. 4를 안 탔으면 `q`는 빈 `Query`.
- `// shortcut: Pref.SingGender 필터 없음 — ㉯ 서버 PR 머지 뒤 rebase해서 scorePool이 돌려준 pref로 거른다`.

- [ ] **Step 1: 실패 테스트** (`recommend_test.go`의 `addSong`/`addEmb`/`axisVec`/`deps` 재사용)
  - `TestSimilarToSetNearSeeds`: 씨앗 2곡(axis 1·2), 가까운 곡 3곡(axis 1~2 사이), 먼 곡 20곡(axis 9) → 결과 앞 3곡이 가까운 곡(순서 무관 집합 비교), 씨앗 없음. `d.Rand` nil.
  - `TestSimilarToSetExcludes`: `exclude`에 넣은 가까운 곡과, 씨앗과 제목·가수가 같은 다른 번호 곡이 결과에 없음.
  - `TestSimilarToSetNoEmbeddingsFallsBack`: 임베딩 없음, 씨앗 2곡 장르 `발라드`; 발라드 25곡·댄스 25곡 → n=10 결과가 10곡, 모두 발라드.
  - `TestSimilarToSetNoSeedsPopular`: 씨앗 없음, 곡 30곡 → 10곡, 첫 곡이 tj 최고.
- [ ] **Step 2: 실패 확인** `go test -p 1 ./internal/airec -run SimilarToSet`
- [ ] **Step 3: 구현**
- [ ] **Step 4: 통과 확인**
- [ ] **Step 5: Commit** `feat(airec): SimilarToSet for explore and keep-list recommendations`

### Task S5: 탐색 API + 보관함별 추천 API

**Files:**
- Create: `internal/handler/explore.go`, `internal/handler/explore_test.go`
- Modify: `router/router.go`

**Interfaces:**
- Consumes: `airec.SimilarToSet`, `airec.RecommendTags`, `airec.LoadPref`, `fillAiSongs`, `sungToday`, `ownKeepList`.
- Produces: `type ExploreSong struct { AiSongResponse; IsSungToday bool \`json:"isSungToday"\` }`, `Explore(db *sql.DB, deps airec.Deps)`, `KeepListRecommend(db *sql.DB, deps airec.Deps)`, `func exploreSongs(ctx context.Context, db *sql.DB, memberID int64, ranked []airec.Scored, sung map[int64]bool) ([]ExploreSong, error)`.
- `next` 씨앗: 오늘 부른 곡 있으면 `sung`(씨앗=그 곡들); 없으면 살아 있는 `CLICK`/`KEEP` 행동 곡(마지막 행동 최근 순 10곡) → `recent`; 없으면 취향 태그 있으면 `RecommendTags` → `taste`; 없으면 `SimilarToSet`(씨앗 없음) → `popular`. `exclude`는 항상 오늘 부른 곡(`taste` 결과에서도 뺀다). n=20.
- 보관함 줄: 살아 있는 곡 3곡 이상인 회원 보관함을 `keep_list_id` 순 최대 5개, 씨앗=그 보관함 최근 곡 50곡, exclude=그 보관함 곡 전부 + 오늘 부른 곡, n=10. 줄들과 `next`는 고루틴으로 동시에(각자 `rand.New`). 0곡인 줄은 응답에서 뺀다.
- `sungToday` 곡도 `ExploreSong`(reasons `[]`, `isSungToday` true), 부른 순.
- `KeepListRecommend`: `ownKeepList` → 404, 씨앗=그 보관함 최근 50곡, exclude=그 보관함 곡 전부 + 오늘 부른 곡, n=20.
- User는 `SingNow`처럼 컨텍스트의 `gender`·`birthYear`로.

- [ ] **Step 1: 실패 테스트**
  - `TestExploreNewMemberPopular`: 곡 30곡, 행동 없음 → `seedKind` `popular`, `next` 20곡, `sungToday` `[]`, `keepLists` `[]`.
  - `TestExploreSungSeeds`: 2곡 `SING` → `seedKind` `sung`, `sungToday` 2곡(`isSungToday` true), `next`에 그 2곡 없음.
  - `TestExploreRecentSeeds`: `CLICK`만 있음 → `recent`.
  - `TestExploreTasteSeeds`: 행동 없음, `member_preference.tags='{ballads}'`, 발라드 태그 곡 25곡 → `taste`.
  - `TestExploreKeepListRows`: 3곡 보관함 1개·2곡 보관함 1개 → `keepLists` 1줄, 그 줄 곡에 그 보관함 곡 없음.
  - `TestKeepListRecommend`: 1~20곡·보관함 곡 없음; 남의 보관함 404.
- [ ] **Step 2: 실패 확인** `go test -p 1 ./internal/handler -run 'Explore|KeepListRecommend'`
- [ ] **Step 3: 구현 + 라우트**
- [ ] **Step 4: 통과 확인** + 전체 `go test -p 1 ./internal/...` (기존 `TestRecommendGeminiDownStillFast` 시간 실패는 변경 전부터 있음 — 따로 적는다)
- [ ] **Step 5: Commit** `feat(explore): explore API and keep-list recommendations`

---

## 앱 (`~/Downloads/singsong-explore`, 브랜치 `claude/keep-explore`, `main` 대상 PR)

앱 공통: zustand·react-query·twrnc 그대로. 테스트는 루트 `__tests__/`(인라인 `jest.mock`, `react-test-renderer`, `useKeep.test.tsx`·`singNow.test.tsx` 방식). 검증 `npx jest`, `npx tsc --noEmit`. 탭 라우트 이름 `mainTabNavigations.SEARCH`('검색')는 그대로 둔다(HomeScreen이 그 이름으로 이동함) — 보이는 이름만 `options.title`로 '탐색'.

### Task A1: API·타입·보관함 목록 store

**Files:**
- Create: `src/api/keepList-api.ts`, `src/api/explore-api.ts`, `src/types/keepList.ts`, `src/store/useKeepListsStore.ts`, `__tests__/keepListApi.test.ts`
- Modify: `src/constants/api.ts`(`API_KEEP_LIST`, `API_EXPLORE` 그룹), `src/types/index.ts`, `src/types/songs.ts`(`SongInfo.isSungToday?: boolean`)

**Interfaces (Produces):**
- 타입: `KeepListItem {keepListId:number; name:string; songCount:number; covers:string[]; isDefault:boolean}`, `ExploreSong = Song & {reasons?: string[]; isSungToday: boolean; isKeep: boolean}`, `SeedKind = 'sung'|'recent'|'taste'|'popular'`, `ExploreResponse {sungToday: ExploreSong[]; seedKind: SeedKind; next: ExploreSong[]; keepLists: {keepListId:number; name:string; songs: ExploreSong[]}[]}`.
- `keepList-api.ts`(모두 `res.data.data` 반환): `getKeepLists(): Promise<KeepListItem[]>`, `createKeepList(name)`, `renameKeepList(id, name): Promise<KeepListItem>`, `deleteKeepList(id): Promise<void>`, `getKeepListSongs(id, filter, cursor, size)` — **`getKeepV2`와 같은 반환(`res.data`, `{data:{songs,lastCursor}}`)**으로 해서 기존 소비 코드를 그대로 쓰게, `addKeepListSongs(id, songIds)`, `removeKeepListSongs(id, songIds)`(DELETE `data:{songIds}`), `getSongKeepLists(songId): Promise<number[]>`, `getKeepListRecommend(id): Promise<ExploreSong[]>`.
- `explore-api.ts`: `getExplore(): Promise<ExploreResponse>`, `postSing(songId)`, `deleteSing(songId)`.
- `useKeepListsStore`: `{lists: KeepListItem[]; selectedId: number|null; lastPicked: number[]; setLists(l); select(id); setLastPicked(ids); reset()}`. `setLists`는 `selectedId`가 목록에 없으면 기본 보관함(`isDefault`)으로 바꾼다. 로그아웃·게스트 로그인 때 `useKeepV2Store.resetKeepList`를 부르는 곳(`useSetting.ts:59`, `useGuestLogin.ts:27`, `useLogin.ts`)에서 `reset()`도.

- [ ] **Step 1: 실패 테스트** `keepListApi.test.ts`: `axiosIns` 기본 export를 mock해서 각 함수의 메서드·경로·본문이 서버 계약 표와 같은지(예: `removeKeepListSongs(3,[7])` → `delete('v1/keep-lists/3/songs', {data:{songIds:[7]}})`, `postSing(9)` → `post('v1/songs/9/sing')`). store: `setLists([기본 1, 2])` 후 `selectedId` 1; `select(2)` 후 `setLists([기본 1])` → 1.
- [ ] **Step 2: 실패 확인** `npx jest __tests__/keepListApi.test.ts`
- [ ] **Step 3: 구현**
- [ ] **Step 4: 통과 확인** + `npx tsc --noEmit`
- [ ] **Step 5: Commit** `feat(keep): keep-list, explore and sing API clients`

### Task A2: 보관 헬퍼 + 보관함 고르기 시트 + 보관 호출 10곳 교체

**Files:**
- Create: `src/utils/keepActions.ts`, `src/store/useKeepPickerStore.ts`, `src/components/message/KeepPickerSheet.tsx`, `src/components/message/KeepListNameSheet.tsx`, `__tests__/keepActions.test.ts`, `__tests__/KeepPickerSheet.test.tsx`
- Modify: `App.tsx`(시트 한 번 마운트), `SongInfo2.tsx`, `SongRelated.tsx`, `useSong.ts`, `useNewSong.ts`, `useAiSong.ts`, `useAiLlmResult.ts`, `SearchFocusScreen.tsx`, `WorldcupResultScreen.tsx`

**Interfaces (Produces):**
- `keepActions.ts`:
  - `addKeep(songId: number): Promise<boolean | null>` — `getKeepLists()`로 store 갱신; 1개 이하면 기존 `postKeep([songId])`(옛 API = 기본 보관함) → `true`; 2개 이상이면 시트를 열고(`useKeepPickerStore.open`) 사용자가 고른 결과를 기다림. 반환 = 끝난 뒤 그 곡이 어느 보관함에든 있으면 `true`, 취소면 `null`.
  - `removeKeep(songId: number): Promise<boolean | null>` — 1개 이하면 `deleteKeep([songId])` → `false`; 2개 이상이면 같은 시트(빼기 전 상태 체크 표시).
  - `refreshKeepStore(): Promise<void>` — 고른 보관함(`selectedId`, 없으면 기본)의 1쪽을 `useKeepV2Store.selectedFilter`로 받아 `setKeepList`·`setLastCursor`·`setIsEnded(false)`. `addKeep`/`removeKeep`이 변경 뒤 부르고, react-query `['explore']`도 invalidate.
- `useKeepPickerStore`: `{request: {songId:number; mode:'add'|'remove'} | null; open(req): Promise<boolean|null>; finish(result: boolean|null)}`.
- `KeepPickerSheet`(PreferenceSheet처럼 `Modal transparent animationType="slide"` + backdrop): 열릴 때 `getSongKeepLists(songId)`로 체크; `mode==='add'`이고 아무 데도 없으면 `lastPicked`(없으면 기본)를 미리 체크. 행 = 이름·곡 수·체크. "새 보관함" → `KeepListNameSheet` → `createKeepList` 후 목록에 넣고 체크. "완료" → 처음 상태와 다른 것만 `addKeepListSongs`/`removeKeepListSongs`, `setLastPicked(체크된 id)`, `finish(체크 하나라도 있음)`. backdrop·닫기 → `finish(null)`.
- `KeepListNameSheet`: `{visible, title, initialName?, onSubmit(name), onClose}`, TextInput `maxLength={20}`, 앞뒤 공백 뺀 이름이 비면 확인 버튼 비활성.
- 호출 10곳: `postKeep([songId]).then(getKeepV2…).then(set…)` 묶음을 `addKeep(songId)`(빼기는 `removeKeep`)로 바꾸고, 결과가 `null`이면 낙관적으로 바꾼 로컬 상태를 되돌리고 토스트를 띄우지 않는다. 결과값으로 로컬 `isKeep`을 맞출 수 있는 곳(SongInfo2·WorldcupResult·AiResultHeader)은 결과로 맞춘다. 자기 `useState(isKeep)`을 가진 아이템(`SongItem`·`SearchSongItem`·`SearchSongV2Item`)은 고치지 않는다 — `// shortcut:` 주석을 헬퍼에: 보관함 둘 이상 회원이 시트를 취소하면 그 아이템 하트가 화면을 다시 열 때까지 바뀐 채로 보임.

- [ ] **Step 1: 실패 테스트**
  - `keepActions.test.ts`: `getKeepLists`가 1개 → `addKeep(5)`가 `postKeep([5])` 부르고 `true`, 시트 안 염. 2개 → `useKeepPickerStore.getState().request`가 `{songId:5, mode:'add'}`; `finish(true)` 하면 `true` 반환; `finish(null)` → `null`, `postKeep` 안 부름. `removeKeep` 1개 → `deleteKeep([5])`, `false`.
  - `KeepPickerSheet.test.tsx`: lists `[A(기본),B]`, `getSongKeepLists` → `[A]`; B 체크·A 해제 후 완료 → `addKeepListSongs(B,[5])`, `removeKeepListSongs(A,[5])`, `finish(true)`; 둘 다 해제 → `finish(false)`.
- [ ] **Step 2: 실패 확인** `npx jest __tests__/keepActions.test.ts __tests__/KeepPickerSheet.test.tsx`
- [ ] **Step 3: 구현 + 10곳 교체** — `git grep -n "postKeep\|deleteKeep" -- src`에 남는 것이 `keep-api.ts`·`keepActions.ts`·`useKeepEdit.ts`·`useKeepSongAddition.ts`(A3에서 바꿈)뿐인지 확인
- [ ] **Step 4: 통과 확인** `npx jest` 전체 + `npx tsc --noEmit`
- [ ] **Step 5: Commit** `feat(keep): pick keep lists when keeping from anywhere`

### Task A3: 보관함 탭 여러 보관함

**Files:**
- Create: `src/components/module/keep/KeepListChips.tsx`, `src/components/module/keep/KeepListRecommend.tsx`, `__tests__/keepLists.test.tsx`
- Modify: `src/hooks/useKeep.ts`, `src/hooks/useKeepEdit.ts`, `src/hooks/useKeepSongAddition.ts`, `src/screens/keep/KeepScreen.tsx`, `src/navigations/stack/KeepStackNavigator.tsx`(헤더 제목이 고른 보관함 이름이면 좋음 — 선택)

**Interfaces:**
- Consumes: A1 API·store, A2 `KeepListNameSheet`, `SingNowCard`, `CustomModal`.
- `useKeep`: 처음에 `getKeepLists()` → `setLists`; 곡 목록 조회·새로고침·필터·무한 스크롤 모두 `getKeepListSongs(selectedId, …)`; queryKey `['keeps', selectedId]`; `selectedId`가 바뀌면 1쪽부터 다시. 반환값에 `lists, selectedId, selectList(id), createList(name), renameList(id,name), deleteList(id)` 추가(만들기 후 그 보관함 선택, 지우기 후 기본 선택, 둘 다 `getKeepLists`로 목록 갱신).
- `useKeepEdit.handleDeleteKeep` → `removeKeepListSongs(selectedId, ids)` 후 `refreshKeepStore()`. `useKeepSongAddition` mutation → `addKeepListSongs(selectedId, ids)` 후 `refreshKeepStore()`.
- `KeepListChips {lists, selectedId, onSelect(id), onCreate(), onLongPress(item)}`: 가로 칩(이름 + 곡 수), 끝에 "+ 새 보관함". 길게 누르면 이름 바꾸기/지우기 선택(기본 보관함은 지우기 없음) — 지우기는 `CustomModal` 확인.
- `KeepListRecommend {keepListId, onPressSong(song)}`: useQuery `['keepListRecommend', id]` → `getKeepListRecommend`; 제목 "이 보관함에 어울리는 곡"; 가로 `SingNowCard`. `KeepSongsV2List`의 footer로 (빈 보관함일 때는 EmptyState 아래).
- KeepScreen: 위에 `KeepListChips`, 나머지 그대로.

- [ ] **Step 1: 실패 테스트** `keepLists.test.tsx`(useKeep.test 방식 Probe): `selectedId` 2일 때 첫 조회가 `getKeepListSongs(2,'recent',-1,20)`; `useKeepEdit` 삭제 확인 → `removeKeepListSongs(2,[…])`(기본 보관함 id 아님); `useKeepSongAddition` 완료 → `addKeepListSongs(2,[…])`; `deleteList(2)` 후 `selectedId`가 기본 id.
- [ ] **Step 2: 실패 확인** `npx jest __tests__/keepLists.test.tsx`
- [ ] **Step 3: 구현** — 기존 `useKeep.test.tsx`가 `getKeepV2` mock에 의존하면 새 API mock으로 맞춘다(동작 기대값은 유지).
- [ ] **Step 4: 통과 확인** `npx jest` 전체 + `npx tsc --noEmit`
- [ ] **Step 5: Commit** `feat(keep): multiple keep lists in the keep tab`

### Task A4: 탐색 탭 + 불렀어요

**Files:**
- Create: `src/screens/search/ExploreSections.tsx`(오늘 부른 곡 칩·이어서 부를 곡·보관함 줄), `src/hooks/useSing.ts`, `__tests__/explore.test.tsx`, `__tests__/useSing.test.tsx`
- Modify: `src/screens/search/SearchScreen.tsx`(내용을 탐색 화면으로), `src/navigations/tab/MainTabNavigator.tsx`(`options={{title:'탐색'}}`, 아이콘은 `src/assets/svg/`의 기존 아이콘 중 탭 아이콘처럼 stroke로 그려지는 것, 없으면 `tabSearch` 유지), `src/components/card/SingNowCard.tsx`(새 props만), `src/components/module/songDetail/SongInfo2.tsx`(불렀어요 버튼)

**Interfaces:**
- `useSing(songId: number, initial: boolean): {sung: boolean; toggle(): Promise<void>}` — 낙관적으로 바꾸고 `postSing`/`deleteSing`, 실패하면 되돌리고 토스트; 성공하면 `['explore']` invalidate.
- `SingNowCard` 새 props: `sung?: boolean; onToggleSung?: () => void` — `onToggleSung`이 있을 때만 카드 아래에 "불렀어요"(체크 아이콘 + 글자, `sung`이면 ACCENT 채움) 작은 버튼. 홈의 기존 사용은 그대로 보임.
- 탐색 화면(SearchScreen 자리), 위에서부터: 머리글 "탐색" + 오른쪽 돋보기(→ `SEARCH_FOCUSED {keyword:''}`); `getExplore` useQuery `['explore']`(탭에 들어올 때마다 refetch — `useFocusEffect`); ① 오늘 부른 곡 칩(없으면 안내 문구 "노래방에서 부른 곡에 '불렀어요'를 누르면 다음 곡을 더 잘 골라 드려요"); ② 머리글 문구 `seedKind`별 — `sung` "이어서 부르기 좋은 곡", `recent` "최근 본 곡과 비슷한 곡", `taste` "내 취향에 맞는 곡", `popular` "요즘 많이 부르는 곡" — 가로 `SingNowCard`(`sung`·`onToggleSung` 넘김); ③ 보관함마다 "<이름>와/과 비슷한 곡"(받침 따라 — 서버 `seedReason`과 같은 규칙) 가로 카드; ④ 기존 `ExploreTagList`. 곡 누르면 `SEARCH_SONG_DETAIL`로 push(기존 SearchResult와 같은 params). 로딩·에러 때도 ④는 보인다.
- `SongInfo2`: 보관 버튼 옆 `flex-1` 형제로 "불렀어요" 버튼(`useSing(songId, !!songInfo?.isSungToday)`, 불렀으면 체크 아이콘·"불렀어요 ✓"처럼 눌린 모양).

- [ ] **Step 1: 실패 테스트**
  - `useSing.test.tsx`: `toggle()` → `postSing(3)`, `sung` true; 다시 → `deleteSing(3)`, false; `postSing` 실패 → false로 되돌림.
  - `explore.test.tsx`(SearchScreen 렌더, `getExplore` mock, 내비게이션 mock): `sungToday: []`이면 안내 문구가 보임; `seedKind:'sung'`이면 "이어서 부르기 좋은 곡"; `keepLists:[{name:'회식',…}]`이면 "회식과 비슷한 곡"; "장르 탐색"(ExploreTagList)이 보임.
- [ ] **Step 2: 실패 확인** `npx jest __tests__/useSing.test.tsx __tests__/explore.test.tsx`
- [ ] **Step 3: 구현**
- [ ] **Step 4: 통과 확인** `npx jest` 전체 + `npx tsc --noEmit` + `npx eslint src --quiet`(새 오류 없음)
- [ ] **Step 5: Commit** `feat(explore): explore tab with sung-today, next songs and keep-list rows`

### Task A5: 에뮬레이터로 로컬 서버에 붙여 확인

- [ ] 서버 worktree에서 로컬 DB(운영 데이터 아님, 시험용 곡·임베딩 몇 개)로 서버를 띄운다.
- [ ] 앱 `.env`(커밋 안 함)에 `HOST=http://10.0.2.2:<port>/api`, `npm run android`.
- [ ] 확인: 탐색 탭(새 사용자 → 인기곡, 불렀어요 누른 뒤 → `sung` 문구와 칩), 곡 상세 불렀어요 토글, 보관함 만들기·이름 바꾸기·지우기, 둘 이상일 때 곡 상세 보관 → 시트, 보관함 화면 편집이 고른 보관함에만 적용, 옛 경로(보관함 하나인 새 회원)는 시트 없이 바로 보관. 스크린샷을 PR 본문에 적는다.

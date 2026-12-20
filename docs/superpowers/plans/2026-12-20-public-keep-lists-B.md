# 공개 보관함 (묶음 B) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 보관함을 공개할 수 있게 하고, 남의 공개 보관함을 둘러보기·담기·좋아요·신고하며, 내 보관함 아래에 비슷한 플리와 비슷한 보관함 기반 추천 곡을 보여준다.

**Architecture:** 서버(`SingSong-Backend`, Go/gin/Postgres)에 `keep_list.is_public`과 `keep_list_report`를 추가하고 `/api/v1/keep-lists/public` API를 만든다. 유사도는 곡의 장르·태그 개수 겹침(airec 집계 재사용). 서버 배포 후 앱(`SingSong-Frontend`)에 보관함 탭·둘러보기·남의 보관함 상세·비슷한 플리 카드를 붙인다.

**Tech Stack:** Go 1.x, gin, database/sql + sqlboiler 모델, Postgres(`pkg.NewTestPG`로 실제 DB 테스트), React Native + react-query + Jest.

**Spec:** `docs/superpowers/specs/2026-12-20-keep-list-public-and-polish-design.md` (묶음 B)

**선행:** 묶음 A 계획(`2026-12-20-app-polish-A.md`)의 Task 2(⋯ 메뉴)·Task 5(`ExploreSongRow` `onAdd`)·Task 7(세로 추천)이 앱에 머지돼 있어야 앱 Task B9·B11·B12가 그 위에 얹힌다.

**작업 위치:** 서버는 이 워크트리(브랜치 `claude/music-app-feature-discussion-04a038`) 또는 새 브랜치 `claude/public-keep-lists`. 앱은 `SingSong-Frontend/.claude/worktrees/public-keep-lists`, 브랜치 `claude/public-keep-lists`. 각 레포 CLAUDE.md 먼저 읽기.

## Global Constraints

- 기존 보관함은 전부 비공개(`is_public default false`). 옛 앱은 `isPublic`을 안 보내므로 계속 비공개.
- 남에게 보이는 조건(공통): `is_public` AND `deleted_at is null` AND 곡 3개 이상 AND 내 것 아님 AND 내가 숨긴(차단) 사람 아님 AND 내가 신고한 보관함 아님. 이 조건은 **한 곳**(`publicKeepListWhere`)에만 쓴다.
- 신고: 한 사람 한 번. **서로 다른 3명** → `is_public = false`. 운영자 알림 없음.
- 게스트(provider `Anonymous`): 공개하기·좋아요·신고 403. 둘러보기·보기·담기·숨기기는 허용.
- 카드에 닉네임 표시. 정렬·커서·동점은 `created_at`(좋아요 트리거가 `updated_at`을 바꾼다).
- 공개 안내 문구: "공개하면 닉네임과 함께 다른 사람에게 보여요". 게스트 문구: "로그인하면 공개할 수 있어요". D1 이유 문구: "비슷한 보관함에 많이 담긴 곡".
- 서버 검증: `go test ./...` + `go vet ./...`. 앱 검증: `npx jest` + `npx tsc --noEmit`.

## Review Focus

1. 남의 **비공개** 보관함 id를 직접 넣어 곡 조회·좋아요·신고를 부르면 404여야 한다(존재 여부도 숨김) → B1, B4, B5 테스트.
2. 신고 3건으로 비공개가 된 뒤 주인이 다시 공개하면, 신고 기록이 남아 있으므로 다음 신고 1건에 다시 비공개 → B5 테스트.
3. 같은 사람이 신고를 두 번 눌러도 1건으로 센다 → B5 테스트.
4. 내 곡이 하나도 없는 사람의 `sort=similar`는 인기순으로 떨어진다(빈 화면 아님) → B4 테스트.
5. 공개 보관함의 곡이 지워져 3곡 미만이 되면 둘러보기에서 빠진다 → B3 테스트.

---

## 서버

### Task B1: 스키마 + 예전 스토리 API 구멍 막기

**Files:**
- Modify: `schema.sql` (keep_list 블록 뒤)
- Regenerate: `internal/db/models` (`sqlboiler psql`, `sqlboiler.toml` 그대로 — 로컬 55433 DB에 schema 적용 후)
- Modify: `internal/handler/playlistStory.go` — `GetKeepForStory` WHERE에 `AND kl.is_public`; `GetSongsFromKeepInStory`는 남의 비공개면 404; `KeepListLike`는 대상이 공개가 아니면 404 + 게스트 403
- Modify: `internal/handler/guest.go` — `rejectGuestID(c *gin.Context, db *sql.DB) bool`(멤버를 읽어 `rejectGuest` 호출; kono.go 255~272행과 같은 에러 처리). 기존 중복 호출부는 건드리지 않는다.
- Test: `internal/handler/publicKeepList_test.go` (새 파일)

```sql
alter table keep_list add column if not exists is_public boolean not null default false;
create index if not exists keep_list_public_idx on keep_list (created_at desc) where is_public and deleted_at is null;
create table if not exists keep_list_report (
    keep_list_id bigint not null references keep_list(keep_list_id),
    reporter_member_id bigint not null,
    reason varchar(255),
    created_at timestamptz not null default now(),
    primary key (keep_list_id, reporter_member_id)
);
```

- [ ] **Step 1: 테스트** — `TestStoryShowsOnlyPublic`: 회원 A의 곡 3개 보관함 2개(하나만 `is_public=true`) → `GetKeepForStory`(다른 회원 B로 호출) 결과 id에 공개 것만. `TestStorySongsHidePrivate`: B가 A의 비공개 id로 `GetSongsFromKeepInStory` → 404. `TestLikeRejectsPrivate`: B가 A의 비공개 id 좋아요 → 404, `likes` 그대로.
- [ ] **Step 2: 실패 확인** — `go test ./internal/handler -run 'TestStory|TestLikeRejectsPrivate'` → FAIL(컬럼 없음).
- [ ] **Step 3: 구현** — schema → 모델 재생성 → 핸들러 수정.
- [ ] **Step 4: 통과 확인** — `go test ./internal/handler ./internal/pkg` PASS (`TestSchemaApplies` 포함).
- [ ] **Step 5: Commit** — `feat(keep): 보관함 공개 칸·신고 표, 예전 스토리는 공개한 것만`

### Task B2: 만들기·이름 바꾸기·목록에 `isPublic`

**Files:** Modify `internal/handler/keepList.go`; Test `internal/handler/keepList_test.go`

**Interfaces:**
- `keepListBody`에 `IsPublic *bool \`json:"isPublic"\``. `KeepListItem`에 `IsPublic bool \`json:"isPublic"\``(`memberKeepLists`·`respondKeepListItem` 쿼리에 컬럼 추가).
- `POST /keep-lists`: `isPublic` 생략 시 false. `isPublic=true`면 `rejectGuestID`.
- `PATCH /keep-lists/:id`: `name`·`isPublic` 중 하나 이상 필요(둘 다 없으면 400 `error - nothing to update`). `name`이 있으면 기존 `keepListName` 검증. `isPublic=true`면 `rejectGuestID`.

- [ ] **Step 1: 테스트** — `TestCreateKeepListPublic`(body `{"name":"회식","isPublic":true}` → 응답 `isPublic: true`, DB true), `TestPatchOnlyPublic`(`{"isPublic":true}` → 이름 그대로, true), `TestPatchEmpty400`, `TestGuestCannotPublish`(provider `Anonymous` 회원 → 403, DB false), `TestListShowsIsPublic`.
- [ ] **Step 2: 실패 확인** — `go test ./internal/handler -run 'KeepList|Patch|Guest'` FAIL.
- [ ] **Step 3: 구현.**
- [ ] **Step 4: 통과 확인** — `go test ./internal/handler` PASS.
- [ ] **Step 5: Commit** — `feat(keep): 보관함 만들기·바꾸기에 공개 여부`

### Task B3: 공통 후보 조건 + 장르·태그 프로필

**Files:**
- Modify: `internal/airec/similar.go` — 새 exported 함수
- Create: `internal/handler/publicKeepList.go`
- Test: `internal/airec/recommend_test.go`(Profile), `internal/handler/publicKeepList_test.go`

**Interfaces:**
- `airec.Profile(ctx context.Context, db *sql.DB, songIDs []int64) (map[string]int, error)` — 곡들의 장르(쉼표 분리, trim)와 태그(`tagSelect()`)를 `"g:"+장르`, `"t:"+태그` 키로 센다. `SimilarToSet` 안의 같은 집계와 규칙이 같아야 한다.
- `airec.Overlap(a, b map[string]int) int` — 키마다 `min(a[k], b[k])`의 합.
- `publicKeepListWhere` (handler 패키지 상수 SQL 조각, 바인드 `$1 = viewerID`) — Global Constraints의 공통 조건. 별칭 `kl`.
- `type publicKeepList struct { KeepListID int64 \`json:"keepListId"\`; Name string \`json:"name"\`; Nickname string \`json:"nickname"\`; MemberID int64 \`json:"memberId"\`; SongCount int \`json:"songCount"\`; Likes int \`json:"likes"\`; Liked bool \`json:"liked"\`; Covers []string \`json:"covers"\`; CreatedAt time.Time \`json:"-"\` }`
- `publicKeepLists(ctx, db, viewerID int64) ([]publicKeepList, error)` — 조건에 맞는 전부(`created_at desc`). `// shortcut: 공개 보관함 전부를 메모리에서 점수 매김, 공개 보관함이 2,000개를 넘으면 미리 계산한 프로필 표로`.
- `keepListProfiles(ctx, db, ids []int64) (map[int64]map[string]int, error)` — 보관함마다 최근 50곡의 Profile을 한 쿼리로.

- [ ] **Step 1: 테스트** — `TestProfileCountsGenreAndTags`(장르 "발라드, 댄스" 곡 + 태그 켠 곡 → 기대 맵), `TestOverlap`(`{"g:발라드":2,"t:x":1}` vs `{"g:발라드":1}` → 1), `TestPublicKeepListsFilter`: 공개 3곡(보임) / 공개 2곡(안 보임) / 비공개 / 내 것 / 내가 차단한 사람 것 / 내가 신고한 것 / 삭제된 것 → 첫 번째만. 공개 3곡짜리에서 곡 1개 `deleted_at` 설정 → 사라짐.
- [ ] **Step 2: 실패 확인** — `go test ./internal/airec ./internal/handler -run 'Profile|Overlap|PublicKeepListsFilter'` FAIL.
- [ ] **Step 3: 구현.**
- [ ] **Step 4: 통과 확인** — 같은 명령 PASS.
- [ ] **Step 5: Commit** — `feat(keep): 공개 보관함 후보 조건과 장르·태그 프로필`

### Task B4: 둘러보기 목록·남의 공개 보관함 곡

**Files:** Modify `internal/handler/publicKeepList.go`, `router/router.go`(`keepLists` 그룹, `/public`을 `/:keepListId`보다 먼저 등록); Test `internal/handler/publicKeepList_test.go`

**Interfaces:**
- `GET /api/v1/keep-lists/public?sort=similar|popular&offset=0&size=20` → `{"lists": []publicKeepList, "nextOffset": int|null}`. `size` 기본 20, 최대 50. 커서는 정수 offset(점수 정렬이 메모리 정렬이라서).
  - `popular`: likes desc, created_at desc.
  - `similar`: 내 모든 보관함 곡(최근 50곡) Profile과 각 후보 Profile의 `Overlap` desc → likes desc → created_at desc. 내 곡이 0곡이면 popular와 같다.
- `GET /api/v1/keep-lists/public/:keepListId/songs` → `{"list": publicKeepList, "songs": []ExploreSong}`(기존 `exploreSongs`로 `isKeep` 채움). 조건 밖이면 404 `error - keep list not found`.

- [ ] **Step 1: 테스트** — `TestBrowsePopularOrder`, `TestBrowseSimilarOrder`(내 곡이 발라드면 발라드 보관함이 먼저), `TestBrowseSimilarFallsBackToPopular`(내 곡 0), `TestBrowsePaging`(25개 → size 20, nextOffset 20, 두 번째 5개 nextOffset null), `TestPublicSongs404ForPrivate`, `TestPublicSongsReturnsList`(닉네임 포함).
- [ ] **Step 2~4:** `go test ./internal/handler -run 'Browse|PublicSongs'` FAIL → 구현 → PASS.
- [ ] **Step 5: Commit** — `feat(keep): 공개 보관함 둘러보기와 곡 보기 API`

### Task B5: 신고 → 3명이면 자동 비공개

**Files:** Modify `internal/handler/publicKeepList.go`, `router/router.go`; Test 같은 테스트 파일

**Interfaces:**
- `POST /api/v1/keep-lists/public/:keepListId/report` body `{"reason": string}`(255자 넘으면 자름). 게스트 403. 대상이 `publicKeepListWhere` 밖이면 404(이미 신고한 것도 밖이므로 두 번째는 404 — 앱은 첫 신고 후 화면을 닫는다). 한 트랜잭션: `insert ... on conflict do nothing` → `select count(*)` ≥ 3이면 `update keep_list set is_public = false`.
- 응답 200 `{"hidden": true}`.

- [ ] **Step 1: 테스트** — `TestReportHidesForReporter`(신고 후 그 사람 둘러보기에서 빠짐, 다른 사람은 보임), `TestReportThreeMakesPrivate`(3명 → `is_public=false`), `TestReportTwiceCountsOnce`(같은 사람 두 번 → 레코드 1개, 두 번째 404), `TestRepublishThenOneReport`(3명 신고 → 주인 PATCH 공개 → 네 번째 사람 신고 1건 → 다시 false), `TestGuestCannotReport`.
- [ ] **Step 2~4:** `go test ./internal/handler -run Report` FAIL → 구현 → PASS.
- [ ] **Step 5: Commit** — `feat(keep): 공개 보관함 신고, 3명이면 비공개`

### Task B6: 어울리는 곡에 D1 섞기 + 비슷한 플리

**Files:** Modify `internal/handler/explore.go`(`keepListRecommend`, `KeepListRecommend`); Test `internal/handler/explore_test.go`(없으면 `publicKeepList_test.go`)

**Interfaces:**
- 응답: `{"songs": []ExploreSong, "playlists": []similarPlaylist}` (기존 `songs` 유지 — 옛 앱 호환).
- `type similarPlaylist struct { Kind string \`json:"kind"\` /* "weekly" | "user" */; ID int64 \`json:"id"\`; Title string \`json:"title"\`; Nickname string \`json:"nickname,omitempty"\`; SongCount int \`json:"songCount"\`; Covers []string \`json:"covers"\` }`
- 후보: 공개된 이번 주 플리(`game.WeeklyPlaylists`의 id들; 곡은 `weekly_playlist_song`) + `publicKeepLists(viewer)`. 이 보관함 Profile과 `Overlap` 상위 2개(겹침 > 0). 하나도 없으면 최신 이번 주 플리 1개(없으면 빈 배열).
- D1: `Overlap` 상위 5개 공개 보관함의 곡 중 이 보관함에 없는 곡·오늘 부른 곡·몰라요 곡 제외, 담긴 보관함 수 desc. 최대 5곡을 기존 20곡 결과의 3·6·9·12·15번째 자리에 끼우고(겹치는 곡은 빼고) 전체 20곡으로 자른다. 끼운 곡 `Reasons = ["비슷한 보관함에 많이 담긴 곡"]`.

- [ ] **Step 1: 테스트** — `TestRecommendPlaylistsSimilarFirst`(발라드 보관함 → 발라드 공개 보관함이 playlists[0], kind "user", nickname 채움), `TestRecommendPlaylistsFallbackWeekly`(겹침 0 → 최신 weekly 1개), `TestRecommendMixesD1`(D1 곡이 3번째 자리, reason 문구), `TestRecommendD1SkipsUnknown`.
- [ ] **Step 2~4:** `go test ./internal/handler -run Recommend` FAIL → 구현 → PASS.
- [ ] **Step 5: Commit** — `feat(keep): 어울리는 곡에 비슷한 보관함 곡과 비슷한 플리`

### Task B7: 서버 배포

- [ ] **Step 1:** `go test ./... && go vet ./...` 통과 → PR(머지는 사용자 "머지해" 후).
- [ ] **Step 2:** 머지 후 운영 DB: B1의 SQL 3문장을 `set role singsong` 으로 `kubectl exec pg-cluster-2 psql` 실행(이번 주 플리 때와 같은 절차). `\d keep_list`에 `is_public`, `\d keep_list_report` 확인.
- [ ] **Step 3:** my-k8s-platform 차트 스키마 복사본에 같은 SQL 반영 + 이미지 태그 갱신 PR → 롤아웃. CI가 결제 문제로 실패하면 Python-Server CLAUDE.md §3 수동 배포 절차.
- [ ] **Step 4:** 운영 확인 — `/api/v1/keep-lists/public` 401(라우트 있음), 토큰으로 `/api/v1/keep/story`가 빈 목록(아무도 공개 안 함), `/health` OK.

## 앱 (서버 배포 후)

### Task B8: API·타입

**Files:** Modify `src/api/keepList-api.ts`, `src/constants/api.ts`(API_KEEP_LIST 경로), `src/types/*`(KeepListItem에 `isPublic`); Test `__tests__/keepListApi.test.ts`, `__tests__/api-paths.test.ts`

**Interfaces (Produces):**
- `createKeepList(name: string, isPublic?: boolean)`, `renameKeepList(id: number, name?: string, isPublic?: boolean)` — 정의된 것만 body에.
- `getPublicKeepLists(sort: 'similar'|'popular', offset: number): Promise<{lists: PublicKeepList[]; nextOffset: number|null}>`
- `getPublicKeepListSongs(id: number): Promise<{list: PublicKeepList; songs: ExploreSong[]}>`
- `reportKeepList(id: number, reason: string): Promise<void>`, `likeKeepList(id: number)`(기존 `/keep/:id/like`)
- `getKeepListRecommend(id)` 반환을 `{songs: ExploreSong[]; playlists: SimilarPlaylist[]}`로 바꾸고 호출부(`KeepListRecommend`) 수정. `playlists`가 없으면(옛 서버) `[]`.
- 타입 `PublicKeepList`, `SimilarPlaylist`는 서버 B3·B6 JSON 그대로.

- [ ] Steps: 경로·body 테스트 작성 → FAIL → 구현 → `npx jest __tests__/keepListApi.test.ts __tests__/api-paths.test.ts` PASS → Commit `feat(keep): 공개 보관함 API 클라이언트`

### Task B9: 공개 스위치(만들 때) + ⋯ 메뉴 공개하기/비공개로

**Files:** Modify `src/components/message/KeepListNameSheet.tsx`(공개 스위치 + 안내 문구; 게스트면 스위치 대신 "로그인하면 공개할 수 있어요"), `src/screens/keep/KeepScreen.tsx`(메뉴에 `isPublic ? '비공개로' : '공개하기'`), `src/hooks/useKeep.ts`(`createList(name, isPublic)`, `setPublic(id, isPublic)`); Test `__tests__/keepLists.test.tsx`

- 게스트 판별은 `useMemberStore`의 provider가 `Anonymous`인지(기존 커뮤니티 화면과 같은 방법 — `__tests__/guestComment.test.tsx` 참고).
- 공개 상태인 칩에는 이름 뒤에 작은 "공개" 글자 배지.

- [ ] Steps: 테스트(스위치 켜고 만들기 → `createKeepList('회식', true)`; 메뉴 "공개하기" → `renameKeepList(id, undefined, true)`; 게스트는 스위치 없음) → FAIL → 구현 → PASS → Commit `feat(keep): 보관함 공개 스위치와 메뉴`

### Task B10: 보관함 탭 [내 보관함 | 둘러보기] + 둘러보기 화면

**Files:** Create `src/components/module/keep/PublicKeepListBrowse.tsx`, `src/components/card/PublicKeepListCard.tsx`; Modify `src/screens/keep/KeepScreen.tsx`(상단 탭, 기본 "내 보관함"); Test `__tests__/publicKeepLists.test.tsx`(새 파일)

- 2열 카드: 앨범 4장(2×2, 없으면 로고), 이름 1줄, `"{songCount}곡 ♥{likes}"`, `"by {nickname}"`.
- 정렬 토글 "나와 비슷한 순"(기본) / "인기순" → `getPublicKeepLists(sort, 0)`; `useInfiniteQuery`로 `nextOffset`까지 이어 받기. 빈 목록 문구 "아직 공개된 보관함이 없어요".
- 카드 누르면 Task B11 화면으로 `keepListId` 전달.

- [ ] Steps: 테스트(탭 전환 → 카드 텍스트 "by 노래왕", 정렬 바꾸면 `sort` 인자 바뀜, 빈 목록 문구) → FAIL → 구현 → PASS → Commit `feat(keep): 공개 보관함 둘러보기 탭`

### Task B11: 남의 공개 보관함 상세

**Files:** Create `src/screens/keep/PublicKeepListScreen.tsx`; Modify `src/navigations/stack/KeepStackNavigator.tsx`에 등록; Test `__tests__/publicKeepLists.test.tsx`

- 위: 이름, `by 닉네임`, ♥ 좋아요(게스트면 누를 때 로그인 안내 토스트), **"통째로 담기"** — `utils/playlist.ts`의 `importPlaylist`를 `(title, songIds)`로 쓸 수 있게 일반화해서 재사용(한도 초과는 기존 한도 시트).
- 목록: `ExploreSongRow`(☆ 보관 = 곡별 담기).
- `⋯`: "신고하기"(사유 한 줄 입력 → `reportKeepList` → 토스트 "신고했어요" 후 뒤로가기 + 둘러보기 쿼리 무효화), "이 사람 숨기기"(기존 차단 API → 같은 처리). 게스트는 신고 메뉴 없음.
- 404 → "볼 수 없는 보관함이에요" 후 뒤로가기.

- [ ] Steps: 테스트(통째로 담기 → 새 보관함 생성+곡 추가 호출; 신고 → API 호출 후 `goBack`; 404 문구) → FAIL → 구현 → PASS → Commit `feat(keep): 남의 공개 보관함 보기·담기·신고`

### Task B12: 내 보관함 아래 "비슷한 플리"

**Files:** Modify `src/components/module/keep/KeepListRecommend.tsx`; Test `__tests__/keepLists.test.tsx`

- A8 세로 목록 아래 `SectionHeader title="비슷한 플리"` + 가로 카드(`PublicKeepListCard` 재사용; weekly는 닉네임 대신 "이번 주 플리"). weekly → 이번 주 플리 상세 화면, user → B11 화면. `playlists`가 비면 섹션 숨김.

- [ ] Steps: 테스트(weekly 1 + user 1 mock → 카드 2개, 누르면 각 화면으로 navigate) → FAIL → 구현 → PASS → Commit `feat(keep): 보관함 아래 비슷한 플리`

### Task B13: 마무리

- [ ] `npx jest` 전체 PASS, `npx tsc --noEmit` 0 에러.
- [ ] iOS 시뮬레이터: 계정 2개로 A가 공개 → B 둘러보기에 보임 → B 신고 → B에게서 사라짐, 게스트로 공개 스위치 없음 확인.
- [ ] PR(머지는 사용자 "머지해" 후). 스토어 빌드는 다음 출시 때.

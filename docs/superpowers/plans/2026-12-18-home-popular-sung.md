# Home popular-sung Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 홈 댓글 띠를 빼고, 실제 사용자가 최근 많이 부르고 담은 곡을 기준 이상일 때만 보여 준다.

**Architecture:** 서버 핸들러 하나가 `member_action`을 모아 곡 id를 고르고 기존 `fillAiSongs`로 곡 정보를 채운다. 앱은 새 모듈이 비면 안 그린다.

**Tech Stack:** Go/Gin/PostgreSQL, React Native + react-query + jest.

**Spec:** `docs/superpowers/specs/2026-12-18-home-popular-sung-design.md`

## Global Constraints
- 최근 30일, `SING`·`KEEP`, `action_score` 합, 회원 2명 이상, 5곡 미만이면 빈 목록, 상위 10곡.
- `provider = 'SAMPLE'` 회원, 지운 행동(`deleted_at`), 탈퇴 회원 제외.
- 사람 수·닉네임은 응답·화면 어디에도 없다. 새 의존성 없음. 운영 DB 변경 없음.

## Review Focus
- 한 사람이 같은 곡을 여러 번 불러도 사람 수는 1 → `TestPopularSungOnePersonManyTimes`.
- 샘플 계정만 많이 담은 곡 → 안 나옴, `TestPopularSungSkipsSampleAndDeleted`.
- 지운 곡(`song_info.deleted_at`) → `fillAiSongs`가 빼는지 확인, 같은 테스트.
- 옛 서버(404)·네트워크 오류 → 앱 모듈 숨김, `popularSung.test.tsx`.

---

### Task 1: 서버 `GET /api/v1/recommend/popular-sung`
**Files:** Create `internal/handler/popularSung.go`, `internal/handler/popularSung_test.go`; Modify `router/router.go` (recommend 그룹), `router/router_smoke_test.go`.
**Produces:** 응답 `data: {songs: AiSongResponse[]}`; `popularSongIDs(ctx, db) ([]int64, error)`.
- [ ] 실패 테스트: `TestPopularSungBelowThresholdEmpty`(2명이 4곡 → songs 빈 배열), `TestPopularSungRanksByScore`(5곡 이상 → 점수 순, 10곡 상한), `TestPopularSungOnePersonManyTimes`, `TestPopularSungSkipsSampleAndDeleted`, 30일 지난 기록 제외.
- [ ] 실패 확인 → 구현(상수 popularDays 30, popularMinPeople 2, popularMinSongs 5, popularLimit 10) → 통과 → `go vet`, 전체 `go test -p 1 ./...` → 커밋.

### Task 2: 앱 모듈 교체
**Files:** Create `src/components/module/PopularSungModule.tsx`, `__tests__/popularSung.test.tsx`; Modify `src/api/song-api.ts`(`getPopularSung(): Promise<Song[]>`), `src/constants`의 API 경로, `src/components/index.ts`, `src/screens/home/HomeScreen.tsx`, `__tests__/homeOrder.test.tsx`; Delete `src/components/module/LatestCommentModule.tsx`, `getCommentLatest`.
- [ ] 실패 테스트: 곡 있으면 제목 "요즘 많이 부르고 담은 노래"와 카드, 빈 배열·오류면 아무것도 안 그림; 홈 순서에서 LatestCommentModule 대신 PopularSungModule(AI 검색 다음, 신곡 앞).
- [ ] 구현 → `npx tsc --noEmit`, `npx jest` → 커밋.

### Task 3: 확인·PR
- [ ] 로컬 서버 + curl로 응답 확인, 두 PR 열기(머지는 "머지해" 때만).

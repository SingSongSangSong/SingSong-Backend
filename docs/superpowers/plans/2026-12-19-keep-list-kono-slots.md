# 보관함 슬롯 = 코노 평가 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:executing-plans. Steps use `- [ ]`.

**Goal:** 보관함 상한을 1 + floor(평가 코노 수/5)로 바꾸고, 앱이 한도에서 코노 지도로 안내한다.
**Architecture:** 백엔드 `keepList.go`에 규칙 함수 하나와 `/slots` 핸들러. 앱은 슬롯 API + 한도 안내 컴포넌트를 기존 새-보관함 흐름 두 곳에 끼운다.
**Tech Stack:** Go/gin + PostgreSQL(test: TEST_DATABASE_URL), React Native + jest.
**Spec:** docs/superpowers/specs/2026-12-19-keep-list-kono-slots-design.md

## Global Constraints
- 규칙 값 5, 기본 1, 평가 기간 제한 없음.
- 목록 응답(`GET /keep-lists`) 모양 바꾸지 않음.

## Review Focus
- 평가 0곳 회원이 두 번째 보관함 만들기 → 400 + nextSlotIn 5.
- 같은 코노를 다시 평가 → 한 곳으로 센다.
- 보관함 삭제 후 다시 만들기 → 성공(삭제된 건 안 셈).
- 다른 회원의 평가는 안 셈.
- 이미 한도 넘게 가진 회원(옛 30 상한 시절) → 기존 유지, 새로 만들기만 400.

---

### Task 1: 백엔드 슬롯 규칙과 만들기 상한
**Files:** Modify `internal/handler/keepList.go`, `router/router.go`, `internal/handler/keepList_test.go` (replace `TestKeepListLimit30`).
**Produces:** `const konosPerKeepListSlot = 5`; `func keepListSlots(rated int) int`; `type KeepListSlots struct{Used, Allowed, RatedKonos, KonosPerSlot, NextSlotIn int}` (json camelCase); `func memberKeepListSlots(ctx, db, memberID) (KeepListSlots, error)`; `func GetKeepListSlots(db) gin.HandlerFunc` at `GET /api/v1/keep-lists/slots`.
- [ ] Tests: `TestKeepListSlotsRule` (0→1, 4→1, 5→2, 9→2, 10→3); `TestKeepListLimitByKonoRatings` (0 평가: 만들기 400, data.nextSlotIn=5, data.allowed=1; 5곳 평가(한 곳은 중복 평가 행 없음—PK) + 다른 회원 평가 5곳: 한 번 성공 후 400; 하나 삭제 후 성공); `TestKeepListSlotsEndpoint` (평가 7곳, 보관함 1개 → used 1, allowed 2, ratedKonos 7, nextSlotIn 3); 기존 30개 보유 회원은 만들기 400.
- [ ] Run → fail. Implement: insert의 상한 서브쿼리를 `1 + (select count(distinct kono_id) from kono_rating where member_id=$1)/5`로(SQL 안에서 같은 규칙을 쓰되 상수는 Go에서 파라미터로). 400 시 memberKeepListSlots를 data로.
- [ ] Run `go test ./internal/handler/ ./router/` → pass. Commit.

### Task 2: 앱 슬롯 API와 한도 안내
**Files (SingSong-Frontend worktree):** `src/constants/api.ts`, `src/api/keepList-api.ts`, `src/types`, new `src/utils/keepSlots.ts`, new `src/components/message/KeepSlotLimit.tsx`, `src/components/message/KeepPickerSheet.tsx`, 보관함 화면의 새-보관함 흐름(`src/hooks/useKeep.ts` 호출부), `__tests__/keepSlots.test.ts`.
**Consumes:** `GET v1/keep-lists/slots` → `KeepListSlots`.
- [ ] Test `slotLimitMessage({used:2, allowed:2, ratedKonos:7, konosPerSlot:5, nextSlotIn:3})` → `'코노 3곳 더 평가하면 보관함을 하나 더 만들 수 있어요 (2/5)'`; `isSlotFull` true/false.
- [ ] Implement; 새 보관함 누르면 슬롯 조회 → 꽉 차면 KeepSlotLimit(문구 + "코노 지도 보기" → KONO_MAP), 만들기 400도 같은 화면.
- [ ] `npx jest`, `npx tsc --noEmit` pass. Commit.

### Task 3: PR 두 개
- [ ] 백엔드 PR, 앱 PR(백엔드 먼저 배포 필요 명시). 머지는 "머지해" 뒤에만.

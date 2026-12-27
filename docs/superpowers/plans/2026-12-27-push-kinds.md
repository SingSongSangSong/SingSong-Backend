# 노래 알림 종류별 스위치 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 동의한 사람이 신곡·또래 차트·주말 알림을 따로 끄고 켠다.

**Architecture:** 서버 동의 행에 boolean 셋을 더하고 `server push`가 그것을 본다. 앱은 바꾼 값만 PUT하고 응답으로 폰 기록을 맞춘다.

**Tech Stack:** Go + Postgres, React Native + zustand + notifee

**Spec:** `docs/superpowers/specs/2026-12-27-push-kinds-design.md`

## Global Constraints
- 1.8.5 앱의 `{"agreed": bool}` 요청은 그대로 동작한다.
- 동의 전에는 어떤 알림도 켜지 않는다.
- 운영 SQL은 두 번 돌려도 안전하고, 이미지보다 먼저 돈다.
- 앱 문장은 모든 언어 파일에 번역을 넣는다.

## Review Focus
- 옛 앱이 동의한 채로 다시 `agreed:true`를 보낸다 → 꺼 둔 종류가 켜지지 않는다 (Task 1)
- 폰 기록에 종류가 없다(1.8.5에서 업데이트) → 셋 다 켜짐으로 보인다 (Task 2)
- 오프라인에서 종류를 끈다 → 다음에 앱을 열 때 보낸다 (Task 2)
- 보내는 사이에 종류를 또 바꾼다 → 늦은 응답이 새 선택을 덮지 않는다 (Task 2)
- 휴대폰 알림이 막혀 있다 → 스위치는 보이고 안내도 그대로다 (Task 2)

### Task 1: 서버
**Files:** Modify `schema.sql`, `internal/handler/marketingConsent.go`, `internal/handler/revisitPush.go`; Create `docs/sql/2026-12-27-push-kinds.sql`; Test `marketingConsent_test.go`, `revisitPush_test.go`
**Produces:** PUT 요청의 선택 값과 PUT·GET 응답의 `newSong`, `peerChart`, `weekend`(boolean); `pushTargets(ctx, db, kind string)`

- [ ] 실패하는 테스트: 종류 저장·유지·재동의 초기화, GET 기본값, 종류를 끈 회원이 대상에서 빠짐
- [ ] 실패 확인 → 구현 → `go test ./...` 통과
- [ ] SQL을 옛 스키마에 두 번 돌려 확인, 커밋, PR

### Task 2: 앱
**Files:** Modify `src/api/member-api.ts`, `src/utils/reminder.ts`, `src/utils/forgetConsent.ts`, `src/store/useReminderStore.ts`, `src/components/module/ReminderSettingRow.tsx`, `src/i18n/*.ts`; Test `__tests__/reminder.test.ts`, `__tests__/reminderSetting.test.tsx`
**Consumes:** Task 1의 응답
**Produces:** `setReminderKind(kind: PushKind, on: boolean, guest: boolean): Promise<void>`

- [ ] 실패하는 테스트: Review Focus 네 줄, 마지막 하나를 끄면 전체 꺼짐, 게스트는 `weekend`만, `weekend` 끄면 예약 없음
- [ ] 실패 확인 → 구현 → `npx jest`, `npx tsc --noEmit`, `npx eslint` 통과
- [ ] 화면 확인, 커밋, PR

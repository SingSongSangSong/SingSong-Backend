# AI 물어봐 결과 👍/👎 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** AI 물어봐 결과 화면에서 👍/👎를 누르면 그 질문의 `llm_search_log` 행에 남는다.

**Architecture:** 서버는 기록을 응답 전에 쓰고 그 번호(`logId`)를 응답에 싣는다. 새 `PUT` 주소가 본인 행의 `good` 칸을 바꾼다. 앱은 `logId`를 결과 화면으로 넘겨 1순위 카드 아래에 한 줄을 그린다. 서버(SingSong-Backend)와 앱(SingSong-Frontend)은 PR을 따로 연다.

**Tech Stack:** Go·gin·PostgreSQL / React Native·TypeScript·jest·@amplitude/analytics-react-native.

**Spec:** `docs/superpowers/specs/2026-12-27-ai-feedback-design.md`

## Global Constraints

- 광고는 넣지 않는다. 👎 이유는 묻지 않는다.
- 평가를 누르라고 화면을 막거나 팝업·토스트를 띄우지 않는다.
- 질문 문장을 앰플리튜드나 서버 로그로 보내지 않는다.
- 기록이 실패해도 AI 답은 그대로 나간다(`logId`만 빠진다).
- 옛 앱(1.8.5 이하)은 응답의 새 칸을 모른 채 그대로 동작해야 한다.
- 다른 회원의 행은 바꿀 수 없다.
- 문구는 한국어 원문이 키: `이 추천 어땠어요?`, `알려줘서 고마워요`, `좋았어요`, `별로예요`. 7개 언어 파일(en, vi, th, id, zh, zhTW, ja)에 모두 넣는다.

## Review Focus

- 기록 insert가 실패할 때(칸이 없는 DB): 200, 곡은 그대로, `logId` 없음 → Task 1 테스트.
- 한도에 걸린 답(`limited`): `logId` 없음 → Task 1 테스트.
- 남의 `logId`·없는 `logId`로 `PUT`: 404, 행은 그대로 → Task 2 테스트.
- `good`이 없는 본문·숫자가 아닌 `logId`: 400 → Task 2 테스트.
- 앱에서 서버 저장이 실패(네트워크 끊김): 화면은 그대로 "알려줘서 고마워요", 예외 없음 → Task 3 테스트.

---

### Task 1: 응답에 `logId`를 싣는다 (서버)

**Files:**
- Modify: `internal/handler/functionCallingWithTypesRecommendation.go` (응답 struct, 기록 부분 131-155행)
- Test: `internal/handler/aiRecommend_test.go`

**Interfaces:**
- Produces: `FunctionCallingWithTypesResponse.LogID *int64` (`json:"logId,omitempty"`). 기록이 성공했을 때만 채운다.

- [ ] **Step 1: 실패하는 테스트**
  - `TestAiRecommendReturnsLogId`: 답의 `logId`가 0보다 크고, `select member_id, search_text from llm_search_log where llm_search_log_id = $1`이 그 회원과 `"발라드"`.
  - `TestAiRecommendLogsSearchWithoutNewColumns`를 `TestAiRecommendAnswersWhenLogFails`로 바꾼다: `alter table llm_search_log drop column plan` 뒤 200, 곡 있음, `logId` 키 없음.
  - `TestAiRecommendLimited`에 한 줄: 한도에 걸린 답에 `logId` 키 없음.
- [ ] **Step 2:** `go test ./internal/handler -run TestAiRecommend -count=1` → FAIL
- [ ] **Step 3:** goroutine과 옛 재시도 두 개를 지우고, 3초 한도의 `insert … returning llm_search_log_id` 한 번으로 바꾼다. 실패하면 문장 없이 로그만 남긴다.
- [ ] **Step 4:** 같은 명령 → PASS
- [ ] **Step 5:** 커밋 `feat(ai): AI 답에 기록 번호(logId)를 싣는다`

### Task 2: 평가를 저장하는 주소 (서버)

**Files:**
- Modify: `schema.sql` (`llm_search_log` alter 줄들 아래), `router/router.go:164` 아래
- Create: `internal/handler/aiFeedback.go`, `internal/handler/aiFeedback_test.go`

**Interfaces:**
- Produces: `handler.AiFeedback(db *sql.DB) gin.HandlerFunc`, 경로 `PUT /api/v2/recommend/recommendation/searchLog/:logId/feedback`, 본문 `{"good": bool}`(필수), 성공 200 `data: null`.
- DB: `alter table llm_search_log add column if not exists good boolean;` (null = 평가 안 함)

- [ ] **Step 1: 실패하는 테스트** (`aiFeedback_test.go`, 행은 `insert into llm_search_log (member_id, search_text) … returning`으로 직접 만든다)
  - 내 행에 `{"good":true}` → 200, `good` = true. 이어서 `{"good":false}` → 200, `good` = false.
  - 다른 회원의 행 → 404, `good`은 null 그대로.
  - 없는 번호 → 404.
  - `{}` → 400. `logId`가 `abc` → 400.
- [ ] **Step 2:** `go test ./internal/handler -run TestAiFeedback -count=1` → FAIL
- [ ] **Step 3:** 구현. `update llm_search_log set good = $1 where llm_search_log_id = $2 and member_id = $3`의 영향 행 수가 0이면 404. 응답은 `pkg.BaseResponse`. 라우터에 `middleware.AuthMiddleware(db)`와 함께 등록.
- [ ] **Step 4:** `go test -p 1 ./... -count=1` → PASS
- [ ] **Step 5:** 커밋 `feat(ai): AI 답 평가(👍/👎)를 기록 행에 남긴다`

### Task 3: 결과 화면 👍/👎 줄 (앱, SingSong-Frontend 워크트리)

**Files:**
- Modify: `src/types/songs.ts`(`LlmSongResponse.data.logId?: number`), `src/types/navigation.ts`(AI 결과 두 곳에 `logId?: number`), `src/api/song-api.ts`, `src/hooks/useAiLlm.ts`(두 `navigate`에 `logId`), `src/screens/llm/AiLlmResult.screen.tsx`, `src/components/module/ai/AiResultHeader.tsx`, `src/i18n/{en,vi,th,id,zh,zhTW,ja}.ts`
- Create: `src/components/module/ai/AiFeedbackRow.tsx`
- Test: `__tests__/aiResultHeader.test.tsx`

**Interfaces:**
- `putAiFeedback(logId: number, good: boolean): Promise<void>` — `PUT v2/recommend/recommendation/searchLog/${logId}/feedback`, 본문 `{good}`.
- `<AiFeedbackRow logId={number} />` — `testID` `ai-feedback-good` / `ai-feedback-bad`, `accessibilityRole="button"`, `accessibilityLabel` `좋았어요`/`별로예요`, `accessibilityState={{selected}}`.
- `AiResultHeader`에 `logId?: number` prop. `logId`가 있고 곡이 1개 이상일 때만 1순위 카드 아래에 줄을 그린다.

- [ ] **Step 1: 실패하는 테스트** (`putAiFeedback`과 amplitude는 `jest.mock`)
  - `logId` 없이 그리면 `ai-feedback-good`이 없다. 곡 0개 + `logId`여도 없다.
  - `logId: 77`로 그리면 "이 추천 어땠어요?"가 보인다. 👍을 누르면 `putAiFeedback(77, true)` 한 번, `amplitude.track('ai_result_feedback', {good: true})`, 문구가 "알려줘서 고마워요".
  - 이어서 👎 → `putAiFeedback(77, false)`. 👎를 한 번 더 → 더 부르지 않는다.
  - `putAiFeedback`이 reject해도 예외 없이 "알려줘서 고마워요".
- [ ] **Step 2:** `npx jest __tests__/aiResultHeader.test.tsx` → FAIL
- [ ] **Step 3:** 구현. 색은 `designatedColor`의 기존 값(선택 `ACCENT`, 기본 `SURFACE`)만 쓴다.
- [ ] **Step 4:** `npx jest` 전체, `npx tsc --noEmit`, `npx eslint src/components/module/ai src/hooks/useAiLlm.ts src/api/song-api.ts __tests__/aiResultHeader.test.tsx` → PASS
- [ ] **Step 5:** 커밋 `feat(ai): AI 결과에 👍/👎를 남긴다`

### Task 4: PR 둘

- [ ] 서버: 푸시, base `master`. 본문에 배포 순서(운영 DB `alter table llm_search_log add column if not exists good boolean;` → 이미지 → my-k8s 태그와 schema 사본).
- [ ] 앱: 푸시, base `main`. 본문에 "서버가 먼저 나가야 줄이 보인다, 옛 서버면 줄이 안 보일 뿐"과 출시는 다음 묶음 버전.

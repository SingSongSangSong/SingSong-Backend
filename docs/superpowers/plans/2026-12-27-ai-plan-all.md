# AI 물어봐 새 구조 전체 켜기 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `AI_PLAN`에 `all,187`을 넣을 수 있게 하고, Gemini 실패 이유와 걸린 시간을 `llm_search_log.plan`에 남긴다.

**Architecture:** 스위치 읽기(`aiFlag`)만 넓히고, `airec.Ask`의 기록 구조체(`planLog`)에 `failed` 한 칸을 더한다. DB 칸·앱·옛 방식 코드는 건드리지 않는다. 스위치 값 자체는 서버 머지 뒤 my-k8s-platform에서 이미지 태그와 함께 바꾼다.

**Tech Stack:** Go, gin, PostgreSQL(jsonb), testify.

**Spec:** `docs/superpowers/specs/2026-12-27-ai-plan-all-design.md`

## Global Constraints

- 질문 문장·회원 정보·오류 문구 전체를 서버 로그나 `plan`에 넣지 않는다. `failed`는 `timeout|rate|busy|other` 넷뿐이다.
- `airec.Recommend`(옛 방식)는 지우지 않는다.
- `AI_PLAN_SHARE`의 뜻은 바꾸지 않는다(같은 `aiFlag`를 쓴다).
- 새 DB 칸 없음. 응답 JSON 모양 그대로.

## Review Focus

- `AI_PLAN="all, 187"`(쉼표 뒤 공백): 187은 시험 계정, 나머지도 켜짐 → Task 1 테스트.
- `AI_PLAN="187,all"`(순서 바뀜): 같은 결과 → Task 1 테스트.
- `AI_PLAN="all"`에서 회원 번호 0: 켜짐, 시험 계정 아님 → Task 1 테스트.
- Gemini 열쇠가 없을 때(`d.Gemini == nil`): `failed=other`, 답은 단순 검색으로 나감 → Task 2 테스트.
- 시간이 모자라 확인을 시작도 못 한 경우: `failed=timeout` → Task 2 테스트.

---

### Task 1: `aiFlag`가 `all`과 회원 번호를 함께 읽는다

**Files:**
- Modify: `internal/handler/aiQuota.go:35-47`
- Test: `internal/handler/aiRecommend_test.go` (`TestAiFlag`)

**Interfaces:**
- Produces: `aiFlag(env string, memberID int64) (on, listed bool)` — 서명 그대로. 쉼표로 나눈 항목 중 `all`이 있으면 `on`, 회원 번호가 있으면 `on, listed`.

- [ ] **Step 1: 실패하는 테스트** — `TestAiFlag`에 더한다

```go
for _, v := range []string{"all,7", "all, 7", "7,all"} {
	t.Setenv("AI_PLAN", v)
	on, listed := aiFlag("AI_PLAN", 7)
	assert.True(t, on && listed, v)
	on, listed = aiFlag("AI_PLAN", 8)
	assert.True(t, on, v)
	assert.False(t, listed, v)
}
t.Setenv("AI_PLAN", "all")
on, listed := aiFlag("AI_PLAN", 0)
assert.True(t, on)
assert.False(t, listed)
```

- [ ] **Step 2:** `go test ./internal/handler -run TestAiFlag` → FAIL (8번 회원이 꺼짐)
- [ ] **Step 3:** `aiFlag`에서 항목을 하나씩 보며 `all`을 기억하고, 주석의 값 설명을 고친다
- [ ] **Step 4:** 같은 명령 → PASS
- [ ] **Step 5:** 커밋 `feat(ai): AI_PLAN에 all과 시험 계정을 함께 적는다`

### Task 2: 실패 이유를 `plan`에 남긴다

**Files:**
- Modify: `internal/airec/ask.go` (`planLog`, `Ask`의 fallback 분기와 확인 실패 분기, `checkSongs`의 "no time left")
- Test: `internal/airec/ask_test.go`

**Interfaces:**
- Produces: `planLog.Failed string` (`json:"failed,omitempty"`), `failKind(err error) string`.
- `failKind`: `context.DeadlineExceeded` → `timeout`, `ErrRateLimited` → `rate`, `errOverloaded` → `busy`, 그 밖 → `other` (모두 `errors.Is`).

- [ ] **Step 1: 실패하는 테스트**

```go
func TestFailKind(t *testing.T) {
	for want, err := range map[string]error{
		"timeout": fmt.Errorf("gemini x: %w", context.DeadlineExceeded),
		"rate":    ErrRateLimited,
		"busy":    fmt.Errorf("gemini x: %w", errOverloaded),
		"other":   errors.New("broken"),
	} {
		assert.Equal(t, want, failKind(err))
	}
}
```

기존 테스트에 더한다(`plan`은 `res.Plan`을 `planLog`로 풀어 본다):
- `TestAskPlanFailureFallsBack`: `Source == "fallback"`, `Failed == "other"`. 같은 테스트에 읽기 호출이 429인 가짜 Gemini(`newTestGemini`) 경우를 더해 `Failed == "rate"`, `Path == "fallback"`.
- `TestAskCheckFailureShowsCandidates`: `"error"`(503)는 `Failed == "busy"`, `"broken"`은 `"other"`, 둘 다 `Unchecked == "error"`.
- `TestAskSlowCheckStillAnswers`, `TestAskNoTimeLeftSkipsCheck`: `Failed == "timeout"`.
- `TestAskKeepsOnlyCheckedSongs`(성공): `Failed == ""`.

- [ ] **Step 2:** `go test ./internal/airec -run 'TestFailKind|TestAsk'` → FAIL
- [ ] **Step 3:** 구현. fallback 분기는 `recommendQuery` 결과에 `planLog{Source: "fallback", Failed: failKind(perr), PlanMS: ...}`를 `Plan`으로 붙인다. "no time left to check"는 `context.DeadlineExceeded`를 감싼다.
- [ ] **Step 4:** `go test ./internal/airec ./internal/handler` → PASS (핸들러 테스트는 `TEST_REDIS_ADDR`를 켜고)
- [ ] **Step 5:** 커밋 `feat(ai): Gemini 실패 이유와 시간을 plan에 남긴다`

### Task 3: PR

- [ ] `go build ./... && go vet ./internal/airec ./internal/handler`
- [ ] 푸시하고 서버 PR을 연다(base `master`). 본문에 배포 순서: 머지 → 이미지 → my-k8s-platform에서 태그와 `AI_PLAN: "all,187"`을 한 PR로.
- [ ] 옛 서버에 `all,187`이 먼저 들어가도 187번만 켜진 지금과 같다(안전)는 것을 본문에 적는다.

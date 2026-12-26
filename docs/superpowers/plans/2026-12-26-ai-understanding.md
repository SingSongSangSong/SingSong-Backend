# AI 물어봐 질문 이해 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** 질문을 이해하고, 도구로 후보를 찾고, AI가 확인한 곡만 답한다.

**Architecture:** `airec.Ask`가 새 길이다: 사람 정보 → 계획(Gemini 1) → 후보 40곡(DB) → 확인(Gemini 2) → 순서. 계획이 실패하면 지금 `Recommend`의 뒷부분을 단순 검색으로 돌린다. 핸들러가 `AI_PLAN`으로 두 길을 고른다.

**Tech Stack:** Go, PostgreSQL(pgvector), Redis, Gemini `generateContent` JSON 응답. 새 의존성 없음.

**Spec:** docs/superpowers/specs/2026-12-26-ai-understanding-design.md

## Global Constraints
- 스위치가 비어 있으면 지금과 똑같다. 스위치 값은 둘 다 빈 값, 회원 번호 목록(쉼표), `all`.
- 전체 8.5초, 계획 4초, 확인 최대 3.5초. 후보 40곡, 곡 수 1~20(기본 20), 답장 60자.
- 좋아요: everyone 5만(모자라면 1만), normal 1만 먼저, hidden 1천 이상 1만 미만. 내 곡·AI가 댄 제목·콕 집은 가수는 순서에만.
- 서버 로그에 질문을 찍지 않는다. AI에 이름·이메일·회원 번호·출생연도·계정 성별·보관함 이름을 보내지 않는다.

## Review Focus
- 확인 AI가 없는 번호나 같은 번호를 두 번 낸다 → 무시하고 중복 없이 보여 준다.
- 확인 AI가 한 곡도 안 고른다 → 0곡. 응답이 깨졌거나 늦다 → 확인 전 후보를 보여 준다.
- 남의 보관함, 지운 보관함·곡이 섞인다 → 절대 안 나온다.
- `AI_PLAN_SHARE`가 꺼졌는데 내 곡이 Gemini 요청 본문에 실린다 → 절대 안 실린다.
- 같은 질문을 다른 사람이 한다 → 남의 취향으로 만든 계획을 저장소에서 꺼내 쓰지 않는다.

### Task 1: 계획 읽기
**Files:** Create `internal/airec/plan.go`, `plan_test.go`; Modify `internal/airec/query.go`(여자키·남자키, 조건 읽기 나누기)
**Produces:** `type Plan struct{ Understood string; Count int; Cond Query; ExcludeTags []string; Fame, Mine string; New bool; Titles []SongRef }`, `PlanCached(ctx, Deps, Vocab, text string, lang string, taste string) (Plan, string, error)`
- [ ] 시험: 허용 목록 밖 값 버리기, 곡 수 1~20, `여자키로`가 성별이 되지 않음, `목풀기`에 음역 없음, 취향 글이 다르면 저장소 열쇠가 다름
- [ ] 구현, `go test ./internal/airec -run Plan` 통과, 커밋

### Task 2: 도구와 좋아요
**Files:** Create `internal/airec/tools.go`, `tools_test.go`
**Produces:** `gather(ctx, Deps, User, Plan, vec) (songs []Scored, mine string, err error)` — `songs`는 최대 40곡, `mine`은 `""|used|empty|nomatch`
- [ ] 시험: 내 보관함만, 남의 것·지운 것 제외, 빈 보관함은 `empty`와 다른 곡, 조건 안 맞으면 `nomatch`, 성별·연도 풀지 않음, 이별 빼기, fame 세 단계, 제목은 가수까지 맞아야 함, 리믹스보다 원곡, 좋아요 적은 제목도 남음, 여러 가수 고르게
- [ ] 구현, 통과, 커밋

### Task 3: 확인과 답장
**Files:** Create `internal/airec/ask.go`, `ask_test.go`; Modify `recommend.go`(`Recommend` 뒷부분을 `recommendQuery`로 나누기)
**Produces:** `Ask(ctx, Deps, User, text, lang string, share bool) (Result, error)`, `Result.Plan []byte`
- [ ] 시험: Review Focus 다섯 가지, 곡 수, 맞는 정도 → 좋아요 순서, 답장 거르기(링크·긴 숫자·따옴표·60자 초과), 가수만 댄 질문은 AI를 한 번만 부름, 계획 실패는 `fallback`
- [ ] 구현, 통과, 커밋

### Task 4: 스위치·기록·탈퇴
**Files:** Modify `internal/handler/functionCallingWithTypesRecommendation.go`, `member.go`, `schema.sql`; Test `aiRecommend_test.go`, `withdraw_test.go`
- [ ] 시험: 꺼짐이면 옛 길, 번호 목록이면 그 사람만 새 길이고 횟수를 세지 않음, `plan` 칸 기록, 칸이 없어도 기록, 탈퇴하면 `plan`이 null
- [ ] 구현, `go test -p 1 ./...` 통과, 커밋

### Task 5: 처리방침 글
**Files:** 앱 레포 `docs/legal/privacy-ko.md`, `privacy-en.md` — 별도 PR. 노션은 사용자 승인 뒤.

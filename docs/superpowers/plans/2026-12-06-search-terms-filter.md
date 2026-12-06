# 실시간 검색어 거르기 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 검색 화면 "실시간 검색어"(`GET /v1/recent/search`)에 곡이 나온 검색어 중 최근 7일 서로 다른 2명 이상이 검색했고 금지어가 없는 것만 보이게 한다.

**Architecture:** `SearchSongsV2`는 결과가 1곡 이상일 때만 `search_log`에 넣는다. `GetLatestSearchApi`는 새 함수 `recentSearchTexts`(SQL 한 번 + Go 금지어 거르기)로 목록을 만든다. 표·응답 모양·앱은 바꾸지 않는다.

**Tech Stack:** Go, gin, sqlboiler, PostgreSQL. 테스트는 `pkg.NewTestPG`(실제 PostgreSQL, `TEST_DATABASE_URL`).

**Spec:** `docs/superpowers/specs/2026-12-06-search-terms-filter-design.md`

## Global Constraints

- 기간 7일, 서로 다른 `member_id` 2명 이상, 묶는 기준 `lower(trim(search_text))`, 최신 검색 시각순, 보여주는 글자는 그 묶음의 가장 최근 원래 글자(앞뒤 공백 제거).
- `size` 기본 10, 1~20으로 자른다. 숫자가 아니면 지금처럼 400.
- 응답은 지금처럼 문자열 배열(`pkg.BaseResponse(c, 200, "success", []interface{}{...})`). 결과가 없으면 빈 배열(`null` 아님).
- 0곡 검색은 `search_log`에 넣지 않는다. 표 구조는 바꾸지 않는다.
- AI 검색 문장 API(`llmSearchApi*.go`)는 건드리지 않는다.

## Review Focus

1. 같은 검색어를 대소문자·앞뒤 공백만 다르게 친 두 사람 → 한 묶음, 2명으로 센다. → `TestRecentSearchTexts` "IU"/" iu ".
2. 한 사람이 같은 말을 여러 번 → 1명이라 안 보인다. → `TestRecentSearchTexts`.
3. 금지어가 띄어쓰기·기호로 쪼개진 경우("씨 발", "시.발") → 걸러진다. → `TestIsBannedSearchText`.
4. 금지어 때문에 빠진 만큼 `size`가 모자라지 않게 SQL은 넉넉히(100개) 읽고 Go에서 자른다. → `TestRecentSearchTexts` 금지어 + size.
5. 지운 기록(`deleted_at`)은 세지 않는다. → `TestRecentSearchTexts`.

---

### Task 1: 거르기 (백엔드)

**Files:**
- Create: `internal/handler/searchTerms.go`
- Create: `internal/handler/searchTerms_pg_test.go`
- Modify: `internal/handler/recentHome.go` (`GetLatestSearchApi`)
- Modify: `internal/handler/searchV2.go` (기록 goroutine)

**Interfaces:**
- Produces:
  - `var bannedSearchWords = []string{...}` — 아래 목록 그대로.
  - `func isBannedSearchText(text string) bool` — 소문자로 바꾸고 공백·기호(`unicode.IsSpace`, `unicode.IsPunct`, `unicode.IsSymbol`)를 지운 뒤 금지어 중 하나라도 들어 있으면 true.
  - `func recentSearchTexts(ctx context.Context, db *sql.DB, size int) ([]string, error)` — SQL로 조건(7일, 2명 이상, `deleted_at is null`)을 만족하는 묶음을 최신순 최대 100개 읽고, 금지어를 빼고 앞 `size`개. 빈 결과는 `[]string{}`.
  - `func logSearch(ctx context.Context, db *sql.DB, memberID int64, text string, found int) error` — `found == 0`이면 아무것도 안 하고 nil. 아니면 지금 코드처럼 `models.SearchLog{...}.Insert`.

금지어 목록(공백·기호를 지운 소문자 기준 포함 검사):
`"시발", "씨발", "씨빨", "시빨", "씨팔", "시팔", "ㅅㅂ", "ㅆㅂ", "병신", "븅신", "ㅂㅅ", "좆", "존나", "졸라", "ㅈㄴ", "개새", "개색", "개쌔", "새끼", "섹스", "sex", "fuck", "shit", "bitch", "보지", "자지", "니미", "느금", "엠창", "애미", "애비", "ㅗ"`

- [ ] **Step 1: 실패하는 테스트** — `searchTerms_pg_test.go`:
  - `TestIsBannedSearchText`(DB 없음): true — "씨발", "씨 발", "시.발", "ㅅㅂ", "FUCK you", "개새끼야"; false — "아이유", "가시", "Fake Love", "보고싶다", "bts".
  - `TestRecentSearchTexts`(NewTestPG): member 3명을 넣고(`insert into member(email, provider) values ...`), `search_log`에 `created_at`을 직접 주어 넣는다:
    - "IU"(회원1, 1시간 전), " iu "(회원2, 30분 전) → 결과에 " iu "가 아니라 "iu"(가장 최근 원래 글자의 trim) 하나.
    - "가시"(회원1, 10분 전 두 번) → 빠짐(1명).
    - "버즈"(회원1·2, 8일 전) → 빠짐(기간).
    - "씨발"(회원1·2·3, 5분 전) → 빠짐(금지어).
    - "윤하"(회원2·3, 20분 전), "윤하"(회원1, deleted_at 있음, 1분 전) → 보이고, 정렬 시각은 20분 전.
    - 결과 순서 = `["윤하", "iu"]`. `size=1`이면 `["윤하"]`. 아무것도 없으면 `[]string{}`(nil 아님).
  - `TestLogSearchSkipsEmptyResults`(NewTestPG): `logSearch(..., found=0)` 뒤 `search_log` 0줄, `found=3` 뒤 1줄.
  - `TestGetLatestSearchApiClampsSize`(NewTestPG, gin 테스트 컨텍스트 `pkg.NewTestGinContext`): 조건을 넘는 검색어 25개를 넣고 `?size=100` → 20개, `?size=0` → 1개, `?size=abc` → 400.
- [ ] **Step 2: 실패 확인** — `TEST_DATABASE_URL=... go test ./internal/handler -run 'TestIsBanned|TestRecentSearch|TestLogSearch|TestGetLatestSearch' -count=1` → 컴파일 오류(함수 없음).
- [ ] **Step 3: 구현** — `searchTerms.go`에 세 함수와 목록. `GetLatestSearchApi`는 크기를 자르고 `recentSearchTexts`를 불러 `[]interface{}`로 바꿔 응답(Swagger 주석 설명에 "최근 7일, 2명 이상, 곡이 나온 검색어만" 한 줄). `SearchSongsV2`의 goroutine은 `logSearch(context.Background(), db, memberId.(int64), searchKeyword, len(songsWithName)+len(songsWithArtist)+len(songsWithNumber))`를 부르고 오류는 지금처럼 `log.Printf`.
- [ ] **Step 4: 통과 확인** — `TEST_DATABASE_URL=... go test ./... -count=1` 전부 통과, `go vet ./...` 깨끗.
- [ ] **Step 5: 커밋** — `git commit -m "feat: recent search terms show only found, multi-member, non-banned terms"`

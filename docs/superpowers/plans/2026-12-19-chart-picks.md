# 인기차트 편집 차트(chart_pick) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 인기차트 15칸을 "회원 3명 이상 행동한 곡 → 편집 차트(chart_pick) → TJ 폴백" 순서로 채운다.

**Architecture:** `chartScheduler.go`의 `BuildChart`에 단계 하나(편집 차트)를 끼우고, 사용자 기반 곡에 회원 수 기준을 건다. 편집 곡은 새 표 `chart_pick`에서 읽는다. 응답 형식·Redis 키는 그대로.

**Tech Stack:** Go, PostgreSQL, Redis, testify (`pkg.NewTestPG`, `pkg.NewTestRedis`)

**Spec:** `docs/superpowers/specs/2026-12-19-chart-picks-design.md`

## Global Constraints

- 칸 이름: gender ∈ {MIXED, MALE, FEMALE}, age_group ∈ {ALL, 10, 20, 30, 40+} (`chartGenders`, `chartAgeGroups` 그대로).
- 사용자 기반 곡 기준: 최근 8주, 서로 다른 회원 **3명 이상**.
- `chart_pick` 읽기 실패는 차트를 멈추지 않는다: `log.Printf("chart_pick skipped: %v", err)` 후 편집 단계만 건너뛴다 (차트는 CronJob `server chart`로 돌고 거기선 Sentry가 초기화되지 않아 로그가 보이는 곳).
- 운영 DB 표는 이미지보다 먼저 만든다. `schema.sql`과 my-k8s schema 사본 둘 다 갱신.
- 테스트: `TEST_DATABASE_URL`(로컬 docker `singsong-pgvector` 55435), `TEST_REDIS_ADDR`(56379), `go test -p 1 ./...`.

## Review Focus

- 편집 곡이 MR이거나 같은 곡이 한 칸에 두 번 → 중복 없이 한 번만(`fillFromPopular`의 have 맵). Task 2 테스트 `TestBuildChartPicksSkipDuplicates`.
- 회원 2명만 행동한 곡은 편집 곡보다 위에 오지 않는다. Task 2 `TestBuildChartNeedsThreeMembers`.
- `chart_pick` 표가 없을 때(배포 순서 어김) 차트는 TJ 폴백으로 생성된다. Task 2 `TestBuildChartWithoutPickTable`.
- 편집 곡이 20개 미만인 칸은 TJ 폴백으로 채워진다. Task 2 `TestBuildChartPicksThenPopular`.
- 행동 회원 수를 MIXED/ALL로 합칠 때 회원이 두 번 세이지 않는다 — 회원은 성별·나이 그룹 하나에만 속하므로 그룹별 합이 곧 전체(근사, 생일·성별 바꾼 회원만 예외). 테스트 없음, 허용.

---

### Task 1: `chart_pick` 표

**Files:**
- Modify: `schema.sql` (weekly_playlist_song 다음)
- Modify: `internal/pkg/testPG_test.go:14` (40 → 41, 주석에 `+ chart_pick`)

- [ ] **Step 1:** 테스트 숫자를 41로 바꾸고 `go test -p 1 ./internal/pkg -run TestSchemaApplies` → FAIL (40 != 41)
- [ ] **Step 2:** `schema.sql`에 추가:

```sql
-- 인기차트 편집 곡. 칸(gender, age_group)마다 position 순. 사용자 행동이 모자란 자리를 채운다.
create table if not exists chart_pick (
    gender varchar(10) not null,
    age_group varchar(5) not null,
    position smallint not null,
    song_info_id bigint not null references song_info(song_info_id),
    primary key (gender, age_group, position)
);
```

- [ ] **Step 3:** 같은 테스트 → PASS
- [ ] **Step 4:** Commit `feat(chart): chart_pick table`

### Task 2: BuildChart 순서 변경

**Files:**
- Modify: `internal/handler/chartScheduler.go`
- Test: `internal/handler/chart_pg_test.go`

**Interfaces:**
- Consumes: Task 1 표.
- Produces: `queryPicks(ctx context.Context, db *sql.DB) (map[string]map[string][]SongStruct, error)` — 키 [gender][age_group], position 순, `song_info` join(폴백 쿼리와 같은 열). `SongStruct.Members int \`json:"-"\``.

- [ ] **Step 1: 실패 테스트** (`chart_pg_test.go`, 도우미 `insertSongs(t, db, n)`·`insertAction(t, db, memberID, songID)`는 필요하면 파일 안에 둔다)
  - `TestBuildChartNeedsThreeMembers`: 곡 s1..s3, s1에 남성 24세 회원 2명, s2에 회원 3명 행동, `chart_pick`에 (MALE,20,1,s3). → MALE_20 순서 `s2, s3, …` (s1은 사용자 기반에서 빠지고 폴백으로만 등장 가능).
  - `TestBuildChartPicksThenPopular`: 곡 25개(popularity = i/100), `chart_pick` (MIXED,ALL)에 s1,s2 → MIXED_ALL 20곡, 앞 둘 `s1, s2`, 셋째 `s25`. FEMALE_10에는 픽 없음 → 첫 곡 `s25`.
  - `TestBuildChartPicksSkipDuplicates`: 회원 3명이 s1 행동(남 24세), `chart_pick` (MALE,20)에 s1,s2 → MALE_20 `s1, s2`로 s1 한 번만.
  - `TestBuildChartWithoutPickTable`: `drop table chart_pick` 후 곡 25개 → `BuildChart` 에러 없음, MIXED_ALL 첫 곡 `s25`.
  - 기존 `TestBuildChartScoresAndSkipsMR`: 회원 1명 → 3명(member_id 1,2,3)으로 바꿔 기대값 유지.
- [ ] **Step 2:** `go test -p 1 ./internal/handler -run BuildChart` → 새 테스트 FAIL
- [ ] **Step 3: 구현**
  - `queryHistory`: `count(distinct ma.member_id) as members`를 `scored_songs`에 추가해 `SongStruct.Members`로 Scan. `updateData`가 기존 곡에 점수 더할 때 `Members`도 더한다.
  - `queryPicks` 추가. 에러는 `errors.Wrap`.
  - `BuildChart`: `picks, err := queryPicks(...)`; 에러면 `log.Printf("chart_pick skipped: %v", err)`, `picks`는 빈 맵. 칸마다 `scored[g][a]`에서 `Members >= 3`만 남긴 뒤 `getTop20ByScore` → `fillFromPopular(·, picks[g][a], g, a)` → `fillFromPopular(·, popular, g, a)`.
- [ ] **Step 4:** `go test -p 1 ./internal/handler ./internal/pkg` → PASS, `go vet ./...` 깨끗
- [ ] **Step 5:** Commit `feat(chart): user picks need 3 members, then chart_pick, then TJ`

### Task 3: 초안 SQL (편집 차트 15칸 × 20곡)

**Files:**
- Create: `docs/charts/2026-12-19-chart-picks.sql`

- [ ] **Step 1:** 멜론 TOP100·TJ TOP100(2026-12-19 화면)과 나이대·성별 상식으로 칸마다 20곡 고르기. 운영 DB 읽기 조회(`kubectl --server=https://100.76.147.16:6443 exec -n dev-avp pg-cluster-2 -c postgres -- psql -U postgres -d singsong`)로 곡번호 → `song_info_id`. MR 곡 제외.
- [ ] **Step 2:** SQL 형식(플리 SQL과 같은 꼴): `begin; create table if not exists chart_pick(...)` (Task 1과 같은 DDL) → `delete from chart_pick;` → `insert … values (gender, age, pos, id) -- 곡 – 가수 (TJ 번호)` 300줄 → 칸별 count 20 검증 `do $$ … raise exception …$$` → `commit;`
- [ ] **Step 3:** 로컬 `singsong-pgvector`에 표만 만들어 문법 확인(id FK 때문에 로컬 실행은 실패해도 됨 — `psql --set ON_ERROR_STOP=1` 운영 드라이런은 `begin … rollback`으로 사용자 승인 후).
- [ ] **Step 4:** 사용자에게 칸별 목록을 보여주고 수정 반영 → Commit `docs(chart): draft chart picks 2026-12-19`

### Task 4: 배포

- [ ] 사용자 "넣어" → 운영 SQL 실행(`set role singsong`), 칸별 20줄 확인
- [ ] PR 생성 → 사용자 "머지해" → 이미지 빌드 → my-k8s 태그 + schema 사본 PR → "머지해" → 롤아웃
- [ ] 다음 정시 뒤 port-forward로 `/api/v2/chart` 15칸이 서로 다른지 확인

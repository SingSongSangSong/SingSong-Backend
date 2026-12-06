# 백엔드 코드 정리 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 아무도 안 부르는 API와 꺼진 의존성을 지우고, 스웨거를 빌드 때 생성하며, pprof를 서버 안으로만 연다. 남는 API의 응답은 그대로다.

**Architecture:** gin 라우터(`router/router.go`) + `internal/handler/*`. 지울 라우트를 먼저 404 테스트로 고정하고 지운 뒤, 의존성을 걷어내고 컴파일러·`go mod tidy`·스모크 테스트로 남은 동작을 지킨다.

**Tech Stack:** Go 1.24, gin, sqlboiler, PostgreSQL(pgx), Redis, swaggo v1.16.3.

**Spec:** `docs/superpowers/specs/2026-12-06-code-cleanup-design.md`

## Global Constraints

- 앱(main)과 1.5.8이 부르는 API는 경로·메서드·응답 모양이 그대로다. 기준은 `router/router_smoke_test.go`의 `smokeReqs`이고, 이 테스트는 고치지 않는다(지운 의존성 때문에 `SetupRouter` 인자 줄이는 것만 예외).
- #271의 `middleware.AdminMiddleware`와 관리용 4개 라우트의 `admin` 미들웨어는 그대로다.
- 테스트 실행: `go test -p 1 ./... -count=1`. `TEST_DATABASE_URL`·`TEST_REDIS_ADDR`가 필요하다(컨트롤러가 준 스크립트로만 실행, 접속 값 출력 금지). 병렬(-p 1 아님)이면 같은 테스트 DB를 지워 실패한다.
- 지운 기능의 테스트는 같이 지운다. 남는 기능의 테스트는 지우지 않는다.
- 커밋 메시지 끝: 빈 줄 + `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

- 대체 경로가 사라짐: Pinecone·Milvus 분기를 지우다가 `RelatedSong`·`HomeRecommendation`·`RefreshRecommendation`·`RelatedSongV2`·`GetRecommendationV2`의 태그/DB 대체 경로까지 지우면 빈 응답이 된다 → 스모크 `requireHomeFallback`, `want200`, `list`가 지킨다(Task 2).
- 같은 파일에 지울 핸들러와 남길 핸들러가 섞임(예: login.go의 `Login`과 `LoginV2`가 쓰는 공용 함수) → 컴파일과 스모크로 지킨다(Task 1).
- `functionCallingWithTypes`가 gRPC 없이도 지금처럼 200 + 빈 목록(`[]`, null 아님) → 스모크 `list: true`(Task 2).
- DB 열기를 `otelsql`에서 `sql.Open("pgx")`로 바꿀 때 연결 설정(최대 연결 수 등)이 빠짐 → `SetupConfig`의 다른 설정 줄은 그대로 둔다(Task 2).
- 스웨거 생성이 Docker 빌드를 깨뜨림 → `docker build` 확인(Task 3).

---

### Task 1: 안 쓰는 API 지우기

**Files:** `router/router.go`, `router/removed_routes_test.go`(새로), `internal/handler/*`(지울 핸들러와 그 테스트), 필요하면 `internal/repository/*`

- [ ] **Step 1: 실패하는 테스트** `router/removed_routes_test.go` `TestRemovedRoutesAreGone`: `router.SetupRouter(nil, nil, nil, nil, nil, nil)`(지금 인자 수)의 `r.Routes()`에 설계 문서 "지울 API"의 (메서드, 경로 패턴) 쌍이 하나도 없는지 본다(녹음 4개는 `/api/v1/record/song`, `/api/v1/record/list`, `/api/v1/record/:songRecordingId/my` GET·DELETE). 요청을 보내는 대신 등록 목록을 보는 이유: `/api/v1/comment/my`는 지운 뒤에도 남는 `/api/v1/comment/:songId`에 걸린다. 같은 테스트에서 `smokeReqs`가 부르는 대표 경로 몇 개(`GET /api/v4/tags`, `GET /api/v2/search/:searchKeyword`, `GET /api/v1/comment/:songId`, `POST /api/v2/recommend/recommendation/functionCallingWithTypes`)는 있어야 한다.
- [ ] **Step 2:** `go test ./router -run TestRemovedRoutesAreGone -count=1` → FAIL(지울 라우트가 아직 있다).
- [ ] **Step 3:** router.go에서 그 라우트를 지우고, 그 때문에 아무도 안 부르게 된 핸들러·함수·파일·테스트를 지운다(`go vet ./...`와 grep으로 확인). 한 파일에 남는 핸들러가 있으면 그 파일은 남긴다.
- [ ] **Step 4:** `go vet ./...` 통과, 전체 테스트(`-p 1`) 통과.
- [ ] **Step 5: 커밋** `refactor: remove API routes no app version calls`

### Task 2: 꺼진 의존성 지우기

**Files:** `conf/config.go`, `main.go`, `router/router.go`, `internal/handler/*`, `proto/`(지움), `middleware/platform.go`(지움), `internal/handler/newSongScheduler.go`(지움), 테스트들의 `SetupRouter` 호출, `go.mod`/`go.sum`

- [ ] **Step 1:** Pinecone·Milvus: `SetupRouter`·`SetupConfig`·핸들러 인자에서 빼고, 핸들러에서는 지금 nil일 때 타는 대체 경로만 남긴다.
- [ ] **Step 2:** gRPC: `proto/` 패키지와 `GRPC_ADDR` 설정을 지운다. `FunctionCallingWithTypesRecommedation`은 지금 `aiServerDisabled()`일 때와 같은 응답(200, 빈 목록)을 늘 준다. 그 핸들러에 `// shortcut: AI 추천은 Go로 다시 만들 때까지 빈 목록` 주석.
- [ ] **Step 3:** S3(녹음은 Task 1에서 지움)·OTel(`otelgin`, `otelsql`→`sql.Open("pgx", dsn)`, `SetupOTelSDK`, `otelLogWriter`, 주석 처리된 OTel 줄)·`PlatformMiddleware`·`newSongScheduler.go`를 지운다.
- [ ] **Step 4:** `SetupRouter(db *sql.DB, rdb *redis.Client, firebaseApp *firebase.App) *gin.Engine`으로 줄이고 호출하는 곳(main.go, 테스트)을 맞춘다. `go mod tidy`.
- [ ] **Step 5:** `go vet ./...`, 전체 테스트(`-p 1`) 통과. go.mod에 milvus·pinecone·aws·otel·grpc가 남지 않았는지 `grep` (간접 의존으로 남는 것은 괜찮다).
- [ ] **Step 6: 커밋** `refactor: drop disabled Milvus, Pinecone, gRPC AI, S3 and OTel`

### Task 3: 스웨거 빌드 생성·pprof 서버 안으로

**Files:** `Dockerfile`, `docs/`(다시 생성), `main.go`

- [ ] **Step 1:** Dockerfile 빌드 단계: `go mod download` 뒤 `RUN go install github.com/swaggo/swag/cmd/swag@v1.16.3`, `COPY . .` 뒤 `RUN swag init -g main.go -o docs`, 그다음 지금 빌드 줄.
- [ ] **Step 2:** 로컬에서 같은 버전으로 `swag init -g main.go -o docs`를 돌려 `docs/`를 커밋한다. 생성된 swagger.json에 지운 경로(예: `/v1/tags`)가 없고 `/v4/tags`가 있는지 grep.
- [ ] **Step 3:** main.go pprof 주소 `127.0.0.1:6060`.
- [ ] **Step 4:** `docker build -t singsong-cleanup-check .` 성공, `go test -p 1 ./...` 통과.
- [ ] **Step 5: 커밋** `build: generate swagger at image build, pprof on localhost only`

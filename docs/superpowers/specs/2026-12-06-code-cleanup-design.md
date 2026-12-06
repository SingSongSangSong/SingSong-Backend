# 백엔드 코드 정리 (A: 한 번에) — 설계

2026-12-06. 사용자가 기능 정리 문서(`docs/superpowers/2026-12-06-feature-inventory.md`)의 정리 후보 중 "A: 한 번에 정리"를 골랐다.

## 왜
라우트 약 120개 중 약 25개는 앱(main)도 옛 앱 1.5.8도 부르지 않는다. 꺼진 의존성(Milvus·Pinecone·gRPC AI·S3·OTel)이 코드와 빌드에 남아 있다. 스웨거 문서는 2024-11 생성본이다. 정리하면 다음 작업(Go 안의 AI 추천, pgvector)이 읽을 코드가 줄어든다.

## 목표 / 하지 않는 것 / 실패
- 목표
  1. 아무도 안 부르는 API를 지운다(아래 목록).
  2. 꺼진 의존성을 지운다.
  3. 스웨거를 빌드 때 생성한다.
  4. pprof는 서버 안(127.0.0.1)에서만 열린다.
- 하지 않는 것
  - 1.5.8이 부르는 API 지우기(1.5.8 강제 업데이트 뒤 따로).
  - 응답 모양 바꾸기, 핸들러 구조 재배치(큰 파일 쪼개기).
  - AI 추천 새로 만들기.
- 실패
  - 앱이나 1.5.8이 부르는 API가 404가 되거나 응답이 바뀐다.
  - 꺼진 의존성 대신 쓰던 대체 동작(태그 칸으로 채우기)이 사라진다.
  - #271의 관리자 토큰이 빠진다.

## 지울 API (경로는 `/api` 포함)
- 태그: `GET /api/v1/tags`, `/api/v2/tags`, `/api/v3/tags`
- 검색: `GET /api/v1/search/:searchKeyword`, `/api/v1/search/artist-name`, `/api/v1/search/song-name`, `/api/v1/search/song-number`, `/api/v1/search/posts`
- 댓글: `GET /api/v2/songs/:songId/comments`, `/api/v3/songs/:songId/comments`, `/api/v1/songs/:songId/comments/hot`, `/api/v1/comment/my`, `/api/v2/posts/:postId/comments`
- AI(v1): `GET /api/v1/recommend/recommendation/ai`, `/api/v1/recommend/recommendation/:pageId`, `POST /api/v1/recommend/recommendation/llm`, `/langchainAgent`, `/functionCalling`, `GET /api/v1/recommend/recommendation/searchLog`
- 기타: `POST /api/v1/member/login`, `GET /api/v1/songs/:songId/link`
- 녹음: `/api/v1/record/*` 4개(S3가 꺼져 500만 준다)

## 지울 의존성과 남길 동작
- Pinecone·Milvus 연결과 SDK.
  - 이를 쓰던 남는 핸들러(`v1/songs/:id/related`, `v2/songs/:id/related`, `v1/recommend/home`, `v1·v2/recommend/refresh`, `v2/recommend/recommendation/:pageId`)는 지금 실제로 도는 대체 경로(태그 칸, DB 조회)만 남긴다.
  - 응답은 지금과 같아야 한다. 스모크 테스트가 이것을 지킨다.
- gRPC AI 서버(proto 5개, `GRPC_ADDR`).
  - 남는 `POST /api/v2/recommend/recommendation/functionCallingWithTypes`는 지금 배포처럼 빈 목록 200을 준다.
- S3(녹음과 함께), OTel(`otelgin`, `otelsql`→`sql.Open("pgx")`, `SetupOTelSDK`, `otelLogWriter`), 전부 주석인 `newSongScheduler.go`, 안 쓰는 `PlatformMiddleware`, 지운 코드 때문에 아무도 안 부르게 된 함수·패키지.
- `go mod tidy`로 go.mod를 줄인다.

## 스웨거·pprof
- Dockerfile 빌드 단계에서 `swag init`(go.mod와 같은 v1.16.3)을 돌린 뒤 빌드한다. 레포의 `docs/`도 한 번 새로 생성해 커밋한다.
- 스웨거는 계속 공개한다(작성자 판단: API 자체가 공개이고, 관리용 API는 #271로 막혔다).
- pprof 서버 주소 `0.0.0.0:6060` → `127.0.0.1:6060`. `kubectl port-forward`로는 계속 쓸 수 있다.

## 검사
- 지운 경로마다 404인 라우터 테스트를 둔다.
- 기존 스모크 테스트(앱 1.5.8 호출 목록, 빈 DB·시드·Firebase 없음)를 전부 통과시킨다.
- `go test -p 1 ./...`, `go vet ./...`, `docker build`를 통과시킨다.

## 작성자 판단
- `v2/recommend/recommendation/ai`(같은 핸들러의 다른 경로)는 남긴다. 목록에 없던 것은 지우지 않는다.
- 스웨거 공개 유지.
- PR은 #271 위에 쌓는다(둘 다 router.go를 고친다).

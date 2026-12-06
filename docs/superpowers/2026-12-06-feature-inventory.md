# 싱송생송 기능 정리 (2026-12-06)

서버(`master` e2d3c18)와 앱(`SingSong-Frontend` main 5ca0982)을 대조한 목록이다. 경로의 `/api`는 생략한다.
"앱"은 지금 main(1.6.0 출시 예정), "1.5.8"은 스토어에 있는 옛 앱이 부르는 API다(`router/router_smoke_test.go` 목록).
"쓰는 곳 없음"은 둘 다 안 부르는 API다. 옛 앱이 강제 업데이트되기 전에는 1.5.8 칸이 있는 API를 지우면 안 된다.

## 1. 기능별 지도

| 기능 | 앱 화면 | 서버 API (앱 / 1.5.8 / 쓰는 곳 없음) |
|---|---|---|
| 로그인·계정 | 스플래시, 로그인, 약관, 설정, 닉네임 | 앱: `v2/member/login`, `v2/member/login/extra`, `v1/member`(조회·닉네임·로그아웃·탈퇴·reissue). 1.5.8: 같음. 없음: `v1/member/login` |
| 차단 | 댓글·글 메뉴, 차단 목록 | `v1/blacklist` GET·POST·DELETE (앱·1.5.8) |
| 곡 상세 | 곡 화면 | 앱: `v1/songs/:id`, `v1/songs/:id/related`, `v1/songs/:id/reviews`(GET·PUT·DELETE), `v1/song-review-options`. 1.5.8: `v2/songs/:id/related`도. 없음: `v1/songs/:id/link` |
| 신곡 | 홈 "이달의 신곡", 신곡 화면 | `v1/songs/new` |
| 검색 | 검색 탭, 보관·글에 곡 추가 | 앱·1.5.8: `v2/search/*` 4개, `v1/recent/search`. 없음: `v1/search/*` 4개, `v1/search/posts` |
| 인기 차트 | 홈 HOT TRENDING | 앱: `v2/chart`. 1.5.8: `v1/chart`도 |
| 태그(장르) | 홈 장르 칩, 태그 결과 | 앱·1.5.8: `v4/tags`, `v2/recommend/refresh`. 1.5.8: `v1/recommend/refresh`, `v1/recommend/home`. 없음: `v1~v3/tags` |
| 곡 댓글 | 곡 화면, 댓글·대댓글·신고 | 앱·1.5.8: `v1/comment` POST, `v1/comment/:songId`, `:id/like`, `report`, `latest`, DELETE, `v1/recent/comment`. 1.5.8: `v1/comment/recomment/:id`. 없음: `v2·v3/songs/:id/comments`, `v1/songs/:id/comments/hot`, `v1/comment/my` |
| 보관함 | 보관 탭, 편집, 곡 추가 | 앱: `v2/keep`, `v1/keep`(GET 한 곳·POST·DELETE), `v1/recent/keep`. 1.5.8: 남의 보관함 이야기(`v1/keep/story`, `:id`, `:id/like`, `:id/subscribe`, `subscribe`)도 |
| 게시판(놀이터) | 놀이터 탭, 글쓰기·상세·신고 | `v1/posts` 12개(앱·1.5.8). 없음: `v2/posts/:id/comments` |
| AI 추천 | 홈 AI 모듈, AI 추천·LLM 화면 | 앱·1.5.8: `v2/recommend/recommendation/:pageId`, `functionCallingWithTypes`, `v2/.../searchLog`. 없음: `v1/recommend/recommendation/ai·llm·langchainAgent·functionCalling`, `v1/.../searchLog` |
| 녹음 | (앱 화면 없음) | 없음: `v1/record/*` 4개. S3가 꺼져 있어 부르면 500 |
| 알림 | (앱 화면 없음) | 없음: `v1/notifications/my`. 관리용: `announcements`, `test` |
| 앱 버전 | 스플래시 | 앱(main)은 강제 업데이트를 Firebase Remote Config(`useInit.ts`)로 한다. 서버 `v1/version/`·`check`는 1.5.8 목록에만 있다. 관리용: `v1/version/update` |
| 운영 | — | `/health`(k8s 확인), `/swagger/*any`(공개), pprof `:6060` |

## 2. 지금 상태에서 동작이 다른 것

- **AI 추천은 사실상 꺼져 있다.**
  - 예전 파이썬 gRPC 서버(`GRPC_ADDR`)가 없으면 LLM 계열 API는 빈 목록을 준다.
  - Milvus·Pinecone 연결 코드는 주석 처리돼 있다.
  - 그래서 관련 곡과 홈 추천은 태그 칸으로 대신 채운다.
- **검색은 Postgres 문자열 검색만 한다.** 곡 정보 칸(장르·연도·태그)은 2026-12-06부터 dump와 멜론 크롤러로 채우는 중이다.
- **관리용 쓰기 API 4개에 인증이 없다** (`version/update`, `song-review-options` POST, `notifications/announcements`, `notifications/test`). PR #271에서 관리자 토큰으로 막는다.
- **녹음 API는 라우트만 살아 있다.** S3가 nil이라 업로드·조회가 500이다.

## 3. 코드 정리 후보 (다음 설계에서 정할 것)

1. **아무도 안 부르는 버전 지우기**
   - 대상: `v1~v3/tags`, `v1/search/*`, `v2·v3/songs/:id/comments`, `v2/posts/:id/comments`, `v1` AI 4개, `v1/searchLog`, `v1/member/login`, `songs/:id/link`, `comments/hot`, `comment/my`, `search/posts`.
   - 남는 핸들러 파일이 줄어든다: 예) tags 4벌 → 1벌, search 2벌 → 1벌, AI gRPC 프록시 4벌 → 1벌.
2. **1.5.8 전용 API.** 1.6.0 출시 뒤 Firebase Remote Config로 1.5.8을 강제 업데이트한 다음에 지운다.
   - 대상: `v1/chart`, `v2/songs/:id/related`, `v1/recommend/home·refresh`, 보관함 이야기 5개, `comment/recomment`, `version/*`.
3. **꺼진 의존성 정리.** Milvus·Pinecone SDK, gRPC proto 5개, S3 녹음, OTel, 전부 주석인 `newSongScheduler.go`(599줄), 안 쓰는 `PlatformMiddleware`.
   - AI 추천을 Go 안에서 다시 만들 때(pgvector 예정) 필요한 것만 새로 쓴다.
4. **스웨거.** 문서가 2024-11-13 생성본이라 지금 라우트와 맞지 않는다. 빌드(Dockerfile)에서 `swag init`을 돌리거나 CI에서 최신인지 검사한다. 운영 공개 여부도 정한다.
5. **노출면.** pprof를 `127.0.0.1:6060`으로 묶는다(port-forward로는 계속 쓸 수 있다). CORS가 `*` + credentials라 브라우저 호출 정책을 정한다.
6. **큰 파일.** `comment.go` 1000줄, `postComment.go` 819줄, `post.go` 724줄, `playlistStory.go` 684줄, `notification.go` 658줄은 1번을 하고 나면 대부분 줄어든다. 그다음에 다시 본다.

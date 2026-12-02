# 싱송생송 재가동 설계 (2026-12-02)

## 왜 하나

스토어에 있는 싱송생송 앱을 실제 사용자에게 다시 연다. 예전 운영 인프라(AWS ECS·RDS MySQL·Pinecone·Milvus)는 모두 내려갔고 DB 데이터도 남아 있지 않다. 집 k8s 클러스터(my-k8s-platform, ArgoCD)에 다시 올리고, DB는 PostgreSQL로 옮긴다. PostgreSQL로 옮기는 이유는 나중에 AI 추천을 pgvector로 다시 만들기 위해서다(Pinecone·Milvus 대체).

## 목표 / 비목표 / 실패 조건

**목표**
- 백엔드(Go)가 PostgreSQL 위에서 돌고, ArgoCD 앱으로 `dev-avp` 네임스페이스에 배포된다.
- TJ 곡 데이터를 다시 수집하고, 곡 태그 20종과 대중성 점수를 LLM(Claude Code 세션)으로 다시 만든다.
- 먼저 안드로이드(갤럭시) 앱만 다시 연다.
- 스토어 앱이 쓰는 API(경로·응답 형식)는 그대로 유지한다.
- 도메인은 `sunzip.org` 아래로 옮긴다.

**비목표 (이번 범위 아님)**
- AI 추천(LLM 검색, functionCalling, 연관곡 벡터 검색). 나중에 pgvector로 따로 설계한다.
- 기존 데이터 이전. 남은 데이터가 없다.
- 멜론에서 장르·발매연도·앨범 이미지 수집. 최소 정보만 모은다는 결정 때문이다(아래 "데이터 수집 원칙").
- ORM 교체, API 버전 정리 같은 리팩터링.
- iOS 재출시와 애플 로그인. 예전 애플 설정은 남아 있지 않다. 다른 개발자 계정으로 옮기는 방법은 따로 논의한다.
- 태깅을 자동으로 돌리는 LLM API 파이프라인. 태깅은 Claude Code 세션에서 수동으로 한다(사용자 결정).

**실패 조건 (동작해도 실패로 본다)**
- 스토어 앱이 쓰는 API가 하나라도 500을 내거나 서버를 죽인다. AI 의존 API 포함.
- 태그 화면이 비어 있는 채로 오픈한다.
- 크롤러가 TJ 사이트에 부담을 줄 만큼 빠르게 요청한다.
- 시크릿이 Git에 평문으로 들어간다.

## 현재 상태 (2026-12-02 확인)

- 백엔드: Go 1.24, Gin, sqlboiler v4(MySQL로 생성한 모델 35개), 테이블 29개. `go build`와 기존 테스트는 통과한다.
- 꼭 필요한 의존성: MySQL과 Redis. 둘 중 하나라도 없으면 `log.Fatal`로 종료된다.
- 꺼진 의존성: Milvus·Pinecone·S3는 코드에서 `nil`로 꺼져 있다. 이를 쓰는 API(`v1/songs/:id/related`, `v1/recommend/home`, `v1/recommend/refresh`, `v2/recommend/recommendation/...`)는 호출하면 nil 참조로 패닉할 수 있다. `v2/recommend/refresh`(태그 화면)는 SQL만 쓰므로 막지 말고 그대로 살린다.
- 시작만 막는 설정: `conf.init()`이 `MILVUS_DIMENSION` 정수 변환에 실패하면 Fatal로 끝난다.
- 운영 모드에서만 켜지는 것: `SERVER_MODE=prod`이면 Datadog tracer와 profiler가 시작된다. 클러스터에는 Datadog이 없다.
- Dockerfile: `go run`으로 실행하고 `SERVER_MODE=test`로 고정돼 있다.
- 차트: Redis 키에서 읽는다. 키를 만들던 스케줄러(`internal/handler/chartScheduler.go`)는 전부 주석 처리돼 있어서 지금은 아무도 차트를 만들지 않는다.
- MySQL 전용 SQL: `searchV2.go`의 `MATCH…AGAINST`(곡명·가수·초성 전문검색), `GROUP_CONCAT`(`postComment*.go`, `playlistStory.go`), `DATE_SUB(NOW(), INTERVAL …)`(`newSong.go`). 직접 쓴 SQL이 있는 파일은 18개다.
- 스토어 앱(SingSong-Frontend 1.5.8): 서버 주소를 빌드할 때 `.env`의 `Config.HOST`로 넣는다. 예전 도메인은 쓸 수 없으므로 **새 HOST로 앱을 다시 빌드해 스토어에 올려야 한다.**
- 앱이 호출하는 API: v1(회원·보관함·댓글·게시판·차트·신곡·곡 상세·리뷰·blacklist·recent), v2(keep·login·chart·search 곡명/가수/곡번호·recommend), `v4/tags`.
- TJCrawl(`~/Downloads/프로젝트/SingSong-TJCrawl`, Python): 이달의 신곡만 가져와서 pymysql로 `INSERT IGNORE`한다. MR·라이브 여부는 TJ 검색에서, 장르·앨범은 멜론에서 가져온다. 전체 곡을 처음부터 채우는 기능은 없다.

## 접근 방식

**백엔드 DB 전환**: 방법은 사실상 하나다. sqlboiler를 유지하고 PostgreSQL 드라이버로 모델을 다시 생성한 뒤, 직접 쓴 SQL만 고친다. ORM을 교체하는 방법은 작업량이 몇 배이고 API 응답 형식이 깨질 위험이 커서 뺐다.

**크롤러·태깅의 위치**: 두 가지를 비교했다.

| | A. Python 별도 레포(TJCrawl 개조) — **선택** | B. Go 백엔드 안 |
|---|---|---|
| 중복 실행 | k8s CronJob 하나라 없음 | 파드를 여러 개 띄우면 중복 실행 |
| 실패 격리 | 크롤링이 실패해도 API는 영향 없음 | API 서버 자원을 같이 씀 |
| 도구 | HTML 파싱·LLM SDK가 편함, 나중에 pgvector 임베딩에 재사용 | Go로 다시 구현해야 함 |
| 비용 | 레포·이미지가 하나 더 생김 | 레포 하나 |

사용자가 A를 골랐다. 서버 이중화를 막지 않는 게 결정적인 이유였다.

**차트 계산** (내 판단): 주석 처리된 Go 차트 로직을 되살리되, API 서버 안에서 돌리지 않는다. 같은 이미지에 `chart` 실행 모드를 추가하고 k8s CronJob(매시)으로 돌린다. 이유는 기존 코드를 재사용할 수 있고 이중화 문제도 없기 때문이다.

## 설계

### 1. 백엔드 (이 레포)

- **DB 연결**: `conf.SetupConfig`를 PostgreSQL 드라이버(pgx stdlib)로 바꾼다. `otelsql` 래핑은 유지한다. 환경변수 이름(`DB_HOST` 등)은 그대로 둔다.
- **스키마**:
  - 지금의 `schema.sql`은 MySQL의 ALTER 이력이 누적된 파일이다. 이를 PostgreSQL용 **최종 상태 DDL 하나**로 다시 쓴다.
  - `schema.sql`은 실제 운영 DB보다 뒤처져 있다(예: `song_info`의 `band`, `hiphop`, `jpop`, `musical`, `melon_likes` 컬럼이 없다). 컬럼의 기준은 생성된 모델(`internal/db/mysql/*.go`)이고, `schema.sql`은 기본값·유니크·FK·인덱스를 참고하는 용도다.
  - `AUTO_INCREMENT`는 `bigint generated always as identity`로 바꾼다.
  - `ON UPDATE CURRENT_TIMESTAMP`는 트리거로 대체하거나 앱에서 갱신한다. sqlboiler가 `updated_at`을 자동으로 채우는지 확인한 뒤 고른다.
  - FULLTEXT 인덱스 4개는 `pg_trgm` GIN 인덱스로 바꾼다.
  - 처음 한 번은 수동으로 적용한다. 이후 변경은 번호를 붙인 SQL 파일로 관리한다.
- **모델**: `internal/db/mysql`을 PostgreSQL로 다시 생성한다. 패키지 경로와 이름을 바꿀지는 구현하는 사람이 정한다. 단 import하는 곳은 전부 따라 바꿔야 한다.
- **SQL 변환**:
  - 검색: `MATCH … AGAINST (? IN BOOLEAN MODE)`는 `pg_trgm` 유사도(`%` 연산자 또는 `similarity()` 정렬)로 바꾼다. 곡명 검색, 초성 검색, 가수 검색이 지금과 비슷한 결과를 내야 한다(검증 항목 참고).
  - `GROUP_CONCAT(x)`는 `string_agg(x::text, ',')`로 바꾼다.
  - `DATE_SUB(NOW(), INTERVAL 1 MONTH)`는 `now() - interval '1 month'`로 바꾼다.
  - 직접 쓴 SQL의 `?` 자리표시자는 `$n`으로 바꾼다.
  - sqlmock 테스트의 기대 쿼리도 함께 고친다.
- **AI 의존 API 막기**:
  - `idxConnection`이나 `milvusClient`가 nil일 때, 해당 핸들러는 지금과 같은 응답 형식에 빈 목록을 담아 200으로 돌려준다.
  - 예외(내 판단): 홈 화면이 쓰는 `v1/recommend/home`과 `v1/recommend/refresh`는 태그별 추천이라 SQL로 대체할 수 있다. 빈 목록 대신 `v2/recommend/refresh`와 같은 SQL로 태그별 상위 곡을 돌려준다. 홈 화면이 비지 않게 하기 위해서다.
  - gRPC 서버를 부르는 핸들러(`functionCallingWithTypes` 등)는 `GRPC_ADDR`가 비어 있으면 같은 방식으로 빈 결과를 돌려준다.
  - 앱 1.5.8이 호출하는 경로를 우선으로 막고, 나머지도 패닉하지 않게만 만든다.
- **차트 핸들러** (빌더 판단): 지금은 Redis 키가 없으면 500을 낸다. 키가 없으면 빈 목록으로 200을 돌려주게 바꾸고, 차트 Job은 다음 시간대 키까지 미리 만든다.
- **설정 정리**:
  - `MILVUS_DIMENSION`을 필수에서 뺀다. 없으면 0으로 둔다.
  - Datadog tracer와 profiler 시작 코드를 지운다. 의존성을 정리하는 김에 `go.mod`에서도 뺀다.
  - `boil.DebugMode`는 local 모드에서만 켠다.
- **차트 모드**: `main.go`에서 실행 인자가 `chart`이면 차트를 한 번 계산해 Redis에 쓰고 종료한다. 로직은 `chartScheduler.go`의 주석을 풀어 쓰고, MySQL 함수(`YEAR(CURDATE())` 등)는 PostgreSQL 문법으로 바꾼다.
- **Dockerfile**: 빌드 단계와 실행 단계로 나눈다. 정적 바이너리를 만들고 distroless 같은 가벼운 실행 이미지를 쓴다. `Asia/Seoul` 시간대 데이터가 필요하다(`time.LoadLocation`). linux/amd64와 arm64로 빌드한다.
- **CI**:
  - master에 머지하면 GHCR에 이미지를 푸시한다. trip 레포와 같은 방식이다.
  - 플랫폼 레포의 이미지 태그를 갱신하는 방식(직접 PR 또는 image-updater)은 trip 레포 워크플로를 그대로 따른다.
  - `prod_ci_cd.yml`(ECS)은 지운다.

### 2. 배포 (my-k8s-platform)

작업 전에 my-k8s-platform 레포의 CLAUDE.md와 docs를 읽는다.

- **ArgoCD 앱**: `argocd-apps/applications/dev-avp/singsong-app.yaml`을 만든다. AVP(argocd-vault-plugin-helm)를 쓰는 trip 앱과 같은 형태다.
- **차트**: `argocd-apps/charts/singsong`을 만든다. trip 차트를 바탕으로 Deployment(replicas 2), Service, Secret(AVP), 차트 CronJob을 둔다. 크롤러 CronJob은 3번 항목에서 같은 차트에 추가한다.
- **값 파일**: `environments/dev-avp/values-singsong.yaml`을 만든다.
- **DB**:
  - `values-cnpg-cluster.yaml`의 `managedRoles`에 `singsong`을 추가하고, `pg-role-singsong` 시크릿은 pg-role-secrets 앱으로 만든다.
  - DB `singsong`과 `pg_trgm` 확장을 만드는 방법은 wishlist DB를 만든 방식을 따른다.
  - managedRoles를 sync하면 역할 비밀번호가 설정되므로, 순서는 `docs/runbooks/db-role-stockdev.md`를 참고한다.
- **Redis**: 이미 떠 있는 `redis-dev-avp`를 쓴다. 다른 앱과 키가 섞이지 않도록 전용 DB 번호를 쓰거나 키 접두사를 붙인다. 지금 코드에는 DB 번호를 고르는 옵션이 없으니 `REDIS_DB` 환경변수를 추가한다.
- **시크릿**: Vault `kv/singsong`에 둔다. 들어가는 값은 DB 비밀번호, Redis 비밀번호, `SECRET_KEY`, 카카오·애플 설정, Firebase 서비스 계정, Sentry DSN이다. LLM API 키는 필요 없다.
- **외부 노출**:
  - Cloudflare 터널에서 nginx-gateway로, 다시 HTTPRoute로 들어온다. `manifests/certificates/singsong.yaml`(Certificate와 HTTPRoute)을 만들고, 실제로 쓰이는 `argocd-apps/manifests/certificates/gateway.yaml`에 `https-singsong` 리스너를 추가한다(`https-trip`과 같은 형태).
  - 호스트는 `singsong.sunzip.org`로 둔다(내 판단). `bootstrap/certificates/`의 예전 `.shop` 리스너(argocd·vault 포함)는 이번 범위에서 건드리지 않는다.
- **헬스체크**: readiness와 liveness probe에 쓸 경로가 있는지 확인하고, 없으면 `/health`를 추가한다. `v1/version` 같은 기존 경로를 써도 된다.
- **로컬 kubeconfig**: 지금 server가 110.10.241.247로 잡혀 있어 TLS 검증이 실패한다. Tailscale IP(100.76.147.16)로 바꾸거나 `setup-kubeconfig.sh`를 다시 돌린다.

### 3. 데이터 수집 (SingSong-TJCrawl)

**데이터 수집 원칙 (사용자 결정)**
- TJ 공식 API나 제휴 경로는 없다. 예전에 문의했지만 응답이 없었다.
- TJ 약관은 무단 수집을 금지한다. 위험을 알고 다른 번호 검색 앱들처럼 운영하기로 했다.
- 저장하는 것은 곡번호, 제목, 가수, MR·라이브 여부, 등록 시점, TJ 인기차트 순위뿐이다. 멜론 수집은 이번 범위에서 뺀다.
- 요청 사이에 최소 1~2초를 쉬고 동시 요청은 하지 않는다. User-Agent는 일반 클라이언트 이름을 쓴다.
- 앱의 곡 화면에 "곡 정보 출처: TJ미디어"를 표기한다. 이건 앱 쪽 작업이다.

**작업 내용**
- DB 드라이버를 pymysql에서 psycopg로 바꾼다. `INSERT IGNORE`는 `INSERT … ON CONFLICT (song_number, song_name, artist_name) DO NOTHING`으로 바꾼다.
- 전체 곡 채우기(backfill)는 한 번만 실행하는 모드로 만든다. 어떤 방식(곡번호 범위 검색, 국가별 목록 페이징 등)으로 전체를 받을지는 현재 TJ 사이트(`/song/accompaniment`, `/song/recent_song`)와 legacy API를 조사해서 정한다. 이건 구현하는 사람이 정한다.
- 범위: 가요·팝송·일본곡 중 무엇을 넣을지도 구현하는 사람이 정한다. 단 LLM 비용과 검색 품질을 고려해 처음에는 가요부터 넣는 걸 권장한다.
- 신곡 모드는 기존 기능이다. 매월(또는 매일) CronJob으로 돌린다.
- 초성 컬럼(`song_name_chosung`, `artist_name_chosung`)은 기존 `get_chosung` 함수로 채운다.
- **TJ 인기차트 수집** (사용자 결정): TJ 인기차트(가요 월간 등)의 곡번호와 순위를 주기적으로 수집해 `song_info.tj_score`에 순위 기반 점수로 넣는다. 차트에서 빠진 곡의 점수를 어떻게 낮출지는 구현하는 사람이 정한다.
- **태깅과 대중성 점수** (사용자 결정: API 파이프라인 없이 Claude Code 세션에서 한다):
  - 크롤러에 두 가지 모드를 둔다. `export-untagged`는 태그가 없는 곡을 파일(곡 ID, 제목, 가수)로 내보내고, `import-tags`는 결과 파일(JSONL)을 읽어 DB에 반영한다.
  - 결과 한 줄에는 곡 ID, 태그 20개 불리언, 대중성 점수(0~1)가 들어간다. `import-tags`는 형식이 틀린 줄을 건너뛰고 몇 줄이 빠졌는지 출력한다.
  - 태그 이름은 `band, hiphop, jpop, musical, classics, finale, high, low, dance, ballads, breakup, rnb, duet, ssum, pop, rainy, carol, office, wedding, military`이다(`internal/handler/listTagsV4.go`의 `tagColumnMappingsV4`와 같다). 각각의 의미는 `v4/tags` 핸들러와 앱의 태그 화면 문구를 기준으로 태깅 지침 문서(크롤러 레포의 `TAGGING.md`)에 적어 두고, 세션마다 같은 지침을 쓴다.
  - 대중성 점수는 새 컬럼 `song_info.popularity`(FLOAT, 기본 0)에 넣는다. 태그를 매긴 시점은 `tagged_at`에 남겨, 다시 내보낼 때 이미 매긴 곡은 빠지게 한다.
  - 처음 전체 태깅은 Claude Code 세션에서 여러 묶음으로 나눠 진행한다. 이후 신곡은 쌓이면 같은 절차로 수동 태깅한다. 태그가 없는 곡은 검색에는 나오고 태그 목록에는 나오지 않는다.
- **배포**:
  - 이미지는 GHCR에 올린다.
  - CronJob은 my-k8s-platform의 `charts/singsong`에 추가한다. 신곡 수집과 TJ 인기차트 수집을 주기적으로 돌린다. 태깅은 CronJob이 아니다.
  - 전체 채우기는 수동 Job으로 한 번 실행한다.

### 4. 인기 순서 (사용자 결정)

곡 순서는 세 가지 신호를 합쳐서 정한다: TJ 인기차트(`tj_score`), LLM 대중성 점수(`popularity`), 앱 안의 행동(보관·댓글·`member_action`).

- **태그 화면 정렬**: 지금 식(`tj_score + 보관 수 + 댓글 수`)에 `popularity` 항을 더한다. 가중치는 구현하는 사람이 정하되, 사용자 행동이 없을 때도 잘 알려진 곡이 위로 오게 한다.
- **차트**: 기존대로 최근 8주 `member_action`으로 계산한다. 행동 데이터가 모자라 20곡을 못 채우면, 남는 자리는 `tj_score`와 `popularity` 상위 곡으로 채운다. 성별·연령대별 차트도 같은 방식으로 채운다.

### 5. 로그인·푸시·앱 재출시 (마지막 단계)

- 안드로이드만 먼저 연다. 카카오 개발자 앱, Firebase 프로젝트, Sentry는 예전 것을 찾아서 쓴다(사용자가 계정에서 확인). 찾지 못한 것은 새로 만들고, 그 값으로 앱을 빌드한다.
- 애플 로그인 환경변수(`APPLE_CLIENT_ID`, `APPLE_ISSUER`)는 비어 있어도 서버가 뜨고, 애플 로그인 요청만 실패하게 둔다.
- Firebase 서비스 계정을 Vault에서 주입한다. 지금 코드는 `GOOGLE_APPLICATION_CREDENTIALS`를 쓴다.
- 앱(SingSong-Frontend)의 `HOST`를 `https://singsong.sunzip.org/api`로 바꾸고 TJ 출처 표기를 추가해 안드로이드로 다시 빌드·출시한다. 앱 작업은 이 문서의 범위 밖이고 별도로 진행한다.

## 진행 순서

1. 백엔드 PostgreSQL 전환과 정리. 로컬 PostgreSQL에서 테스트가 통과해야 한다.
2. 플랫폼에 배포한다. 빈 DB로 시작하고, `app_version`과 `song_review_option` 같은 기본 데이터는 시드로 넣는다.
3. 크롤러 전환, 전체 채우기, TJ 인기차트 수집, Claude Code 세션 태깅, 인기 순서 반영.
4. 로그인·푸시 확인, 안드로이드 앱을 새 HOST로 재출시.

## 검증

- `go test ./...` 통과. sqlmock 테스트는 PostgreSQL 쿼리 형태로 갱신한다.
- 로컬 PostgreSQL에 스키마를 적용한 뒤, 앱 1.5.8이 호출하는 API 목록을 차례로 호출했을 때 5xx가 없어야 한다. AI 의존 API도 포함이다.
- 검색: 대표 질의(완성형 곡명, 초성 "ㅅㄹㅎ", 가수명, 띄어쓰기 변형)로 기대한 곡이 상위에 나온다.
- 배포 뒤 `https://singsong.sunzip.org/api/v1/version`(또는 헬스 경로)이 응답하고, 파드 2개가 Ready이며, 차트 CronJob이 Redis 키를 만든다.
- 크롤러: 신곡 수집을 두 번 돌려도 중복이 생기지 않는다. `export-untagged`를 다시 돌리면 이미 태그가 있는 곡은 빠진다.
- 태깅 뒤 태그 20종 각각에 곡이 있고, 태그 목록 상위에 잘 알려진 곡이 온다.
- 행동 데이터가 없는 상태에서도 차트 API가 20곡을 돌려준다.

## 구현하는 사람에게 맡기는 것

- sqlboiler 패키지 경로와 이름
- `updated_at` 자동 갱신 방식(트리거 또는 앱)
- `pg_trgm` 검색의 임계값과 정렬 방식
- TJ에서 전체 곡을 받는 구체적인 방식과 수집 범위(국가)
- 태깅 지침 문구와 묶음 크기
- 인기 순서 식의 가중치, `tj_score` 환산 방식
- 이미지 태그 갱신 자동화 방식(trip 레포를 따른다)

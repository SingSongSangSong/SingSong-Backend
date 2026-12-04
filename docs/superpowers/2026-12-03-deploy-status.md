# 싱송생송 배포 진행 상황 (2026-12-03 기록)

2단계(플랫폼 배포)를 어디까지 했고 무엇이 남았는지 적어 둔다. 자세한 절차는 my-k8s-platform의 `docs/runbooks/singsong-deploy.md`에 있다.

## 끝난 것

- 1단계(백엔드 PostgreSQL 전환): [SingSongSangSong/SingSong-Backend#266](https://github.com/SingSongSangSong/SingSong-Backend/pull/266) 머지됨. master = `a2ce347`.
- 이미지: `ghcr.io/singsongsangsong/singsong-backend:a2ce347` 빌드·푸시 성공(CI 테스트·빌드 통과).
- 배포 매니페스트: [ReviewStudy/my-k8s-platform#177](https://github.com/ReviewStudy/my-k8s-platform/pull/177) 2026-12-03 머지됨(main = `0a8b7ef`). 작업 폴더는 `~/Downloads/프로젝트/my-k8s-platform-wt-singsong`, 브랜치 `feat/singsong-deploy`.
- 2026-12-03 21:58 진행: 1번(Vault)·3번(앱 등록) 끝. Secret 3개 `SecretSynced`, 서버 이미지 `a2ce347` 받아짐(`ghcr-secret` 통함). 파드 2개는 DB 역할 `singsong`이 없어 비밀번호 인증 실패로 재시작 중 — 4번(사용자가 `cnpg-cluster-dev-avp` SYNC)을 기다린다. 그 앱은 새 커밋 `0a8b7ef`를 보고 있고 `Cluster/pg-cluster`가 OutOfSync.
- 2026-12-03 22:05 진행: 4번(사용자 SYNC)·5번 끝. 역할 `singsong` reconciled, `Database singsong` 적용됨, `singsong-schema` Job 완료(`show_trgm` 결과 비어 있지 않음), 파드 2개 Ready. 게이트웨이 리스너 `https-singsong`·인증서 `singsong-cert`(발급됨)·`singsong-route` 적용. 클러스터 안에서 게이트웨이(10.103.219.93)로 확인: `GET /api/v1/version/` 200(TLS 검증 통과), 관리자 경로 3개 POST는 500(차단), `/swagger` 404. 밖에서는 아직 접속 안 됨 — 6번(Cloudflare Public Hostname)을 기다린다.
- 2026-12-03 22:17 **2단계 배포 끝**: 사용자가 Cloudflare Public Hostname을 추가했다. Cloudflare(104.21.53.8)를 거쳐 밖에서 확인: `GET https://singsong.sunzip.org/api/v1/version/` 200(android 한 줄), 관리자 경로 3개 POST 500, `/swagger` 404, 파드 2개 Ready, ArgoCD `singsong` Synced/Healthy.
  - 시크릿은 Vault Secrets Operator(VSO)로 받는다. Vault 경로는 `kv/singsong`.
  - DB는 CNPG `pg-cluster`(PostgreSQL 18.1)에 `singsong` 데이터베이스를 `C.UTF-8`로 만든다. 스키마는 PostSync Job이 넣는다.
  - 로컬 PostgreSQL 18에서 스키마 적용, 한글 trigram, Go 테스트, 스모크 테스트를 확인했다.

## 아직 확인 안 된 것

- VSO가 Vault에서 실제로 값을 받아오는지. Vault 스크립트를 돌린 뒤 첫 배포에서 확인된다.
- 이미지 받아오기. GHCR 패키지 `singsong-backend`가 **비공개**다. 클러스터의 `ghcr-secret`이 이 조직 패키지를 읽을 수 있는지 모른다. 안 되면 패키지를 공개로 바꾼다(GitHub → SingSongSangSong 조직 → Packages → `singsong-backend` → Package settings → Change visibility → Public).

## 남은 순서

| # | 누가 | 할 일 |
|---|---|---|
| 1 | 사용자 | Vault 접속(`kubectl --server=https://100.76.147.16:6443 port-forward -n vault svc/vault-dev-active 18200:8200`, `vault login`) 후 `sh docs/vso/singsong-vault-setup.sh` 실행. 끝에 `DB_PASSWORD`, `SECRET_KEY` 키 이름과 역할 정보가 나오면 성공 |
| 2 | 사용자 (나중에 해도 됨) | `vault kv patch kv/singsong`으로 `KAKAO_REST_API_KEY`, `SENTRY_DSN`, `FIREBASE_SERVICE_ACCOUNT_JSON` 넣기. 없으면 해당 기능만 꺼진다 |
| 3 | Claude | PR #177 머지, `kubectl apply -f argocd-apps/singsong-app.yaml`, Secret 3개(`singsong-env`, `singsong-redis`, `pg-role-singsong`) 생성 확인, 이미지 받아오기 확인 |
| 4 | 사용자 | ArgoCD 화면에서 `cnpg-cluster-dev-avp`의 APP DIFF가 `singsong` 역할 추가뿐인지 보고 SYNC. 다른 변경이 섞여 있으면 Sync하지 않는다 |
| 5 | Claude | DB 생성과 스키마 Job 로그 확인(`show_trgm('사랑')`이 비어 있지 않아야 함). `manifests/certificates/gateway.yaml`, `singsong.yaml` 적용 |
| 6 | 사용자 | Cloudflare Zero Trust → Tunnels → Public Hostname에 `singsong.sunzip.org` 추가. Service·TLS 설정은 `trip.sunzip.org`와 같게 |
| 7 | Claude | `https://singsong.sunzip.org/api/v1/version/` 200, 관리자 API 3개 차단, 파드 2개 Ready, 차트 작업 수동 실행 후 Redis 키 확인 |

## 그다음

- 3단계: TJ 곡 수집, 태그, 인기 순서. 그전까지 곡 목록은 비어 있다.
- 4단계: 로그인·푸시 확인, 앱 HOST를 `https://singsong.sunzip.org/api`로 바꿔 안드로이드 재출시.
- 2026-12-03에 사용자가 세 레포(백엔드·프론트·TJ 크롤러) 전수 조사와 정비를 요청했다. 데이터 수집을 먼저 본다.

## TJ 크롤러 새로 쓰기 (2026-12-03, 만들기까지 끝남)

- 설계·계획: 크롤러 레포 `docs/superpowers/specs/2026-12-03-crawler-rewrite-design.md`, `docs/superpowers/plans/2026-12-03-crawler-rewrite.md`.
- 코드: `~/Downloads/프로젝트/SingSong-TJCrawl`, 브랜치 `claude/crawler-rewrite`(끝 커밋 `04c7e5a`). `crawl.py` 하나에 모드 4개(`new`, `chart`, `backfill-fetch`, `backfill-load`). 테스트 67개 통과.
- 배포: `~/Downloads/프로젝트/my-k8s-platform-wt-crawler`, 브랜치 `feat/singsong-crawler`(끝 커밋 `4b0ff65`, PR 177 브랜치 위). CronJob 두 개(이미지 태그를 넣기 전에는 꺼짐)와 `KubeJobFailed` 알림.
- 전체 곡 받기 시작(2026-12-03 21:53): 첫 단위 KOR 1은 267쪽·요청 267회로 끝(쪽당 100곡, 나라 구분 동작 확인). 미리보기: KOR 26,688곡, mr 368, live 18, 처음 보는 아이콘 없음, 단위 안 중복 없음, 빠진 곡 0. 22:10부터 KOR 나머지 9단위(0,2~9)를 5분씩 쉬며 받는 중. ENG·JPN은 다른 날. DB에 넣기는 아직 안 했다.
- 2026-12-03 22:40 중간 넣기: 그때까지 받은 쪽(KOR 1·0 전부, KOR 2 일부)에서 본 한국 곡 44,750곡을 클러스터 DB `song_info`에 넣었다(0 → 44,750, MR 1,319, 등록일 있는 곡 23,229). 등록일 목록에만 있고 아직 쪽에서 못 본 곡 16,053개는 나라를 몰라 뺐다 — `backfill-load`를 그대로 돌리면 나라가 빈 채로 들어가고 기존 행은 안 바뀌므로, **30단위를 다 받기 전에는 `backfill-load`를 돌리지 않는다**. 중간 넣기는 `crawl.build_load` 결과에서 `country`가 있는 곡만 `insert_songs`로 넣은 일회용 스크립트로 했다. 다 받은 뒤 `backfill-load`를 한 번 돌리면 나머지가 들어간다(이미 있는 곡은 건너뜀). DB 접속: `kubectl --server=https://100.76.147.16:6443 port-forward -n dev-avp svc/pg-cluster-rw 15432:5432`, `DB_HOST=localhost DB_PORT=15432 DB_SSLMODE=require`, 비밀번호는 Secret `pg-role-singsong`.
- 2026-12-04 01:10 한국 곡 끝: KOR 10단위(2,391쪽)를 다 받고 같은 방식으로 넣어 `song_info`가 59,480곡이 됐다(전부 KOR, 곡번호 1~99,995, MR 1,562, 등록일 있는 곡 32,717). 나라를 몰라 뺀 곡은 6,565개로 줄었다. 00:25에 KOR 8의 8쪽에서 "곡이 없다"로 한 번 멈췄는데, 30초 뒤 같은 쪽을 다시 받으니 정상(100곡)이었고 이어받기에서는 다시 나오지 않았다 — 그 빈 응답 본문은 크롤러가 남기지 않아 못 봤다. 마지막 두 단위(8·9)에서 새로 나온 곡이 51개뿐이라 번호 검색이 "그 숫자를 포함"이라는 점이 확인됐다. 남은 것: ENG·JPN 20단위 받기(사용자 답 기다림) → 그 뒤 `backfill-load` 한 번.
- 2026-12-04 07:08 사용자 지시로 ENG·JPN 20단위 받기 시작(같은 속도, 단위 앞 5분 쉼, 빈 쪽은 5분 뒤 두 번까지 재시도, 차단이면 바로 멈춤 — 임시 스크립트). 검색 API: `/api/v1/search/*`는 로그인 없이 열려 있어 밖에서 호출해 200 확인(통합·곡명·가수·곡번호, 0.2~0.4초). 앱은 `/api/v2/search/*`를 쓰고 이쪽은 로그인 토큰이 필요해 아직 호출 못 했다(익명 로그인은 회원 행을 하나 만든다). 응답의 `melonLink`는 전부 기본값, 앨범·유튜브 링크는 비어 있다 — TJ 데이터에 없는 값.
- 2026-12-04 07:18 v2 검색 확인: 사용자 허락으로 익명 로그인(`POST /api/v2/member/login`, provider `Anonymous`)을 한 번 호출해 시험 회원 1명이 생겼다(200, 토큰 발급 — 익명 로그인 동작 확인). 그 토큰으로 `/api/v2/search/` 통합·곡명·가수·곡번호 4개 모두 200, 0.3~0.4초. 결과가 1건뿐이어도 `nextPage`가 2로 나온다(미확인 버릇). ENG 0 단위는 26쪽으로 한국(190~268쪽)보다 훨씬 작다.
- 2026-12-04 12:50 곡 넣기 완료: 30단위(파일 2,936개) 미리 보기를 사용자에게 보인 뒤 사용자 답 "같이 넣어"로 `crawl.py backfill-load`를 실제로 돌렸다. 새로 13,917곡(ENG 6,666 · JPN 6,690 · 나라 모름 561), 기존 KOR 59,480곡은 건너뜀. DB 합계 73,397곡으로 미리 보기와 같다. 나라 모름 561곡은 등록일 목록에만 있는 곡(대부분 중국곡·한국 메들리)이라 `country`가 NULL이다. 밖에서 `/api/v1/search/artist-name`으로 Taylor Swift·YOASOBI 검색 200(0.4~0.5초) 확인.
- 참고: TJ는 아이유를 `IU`로 적는다. "아이유"로 가수 검색하면 안 나온다(검색 품질은 나중 과제). 검색 API는 로그인 토큰이 필요해 밖에서 호출 확인은 못 했다.
- 알림을 배포하면 `dev-avp`에 실패 상태로 남은 Job 15개(ghost 백업 10, stockdb 주간 백업 3, dev-db-sync 2)에 바로 울린다.
- PR: 크롤러 https://github.com/SingSongSangSong/SingSong-TJCrawl/pull/1 은 2026-12-03 머지됨(main = `ea5360c`). 이미지 `ghcr.io/singsongsangsong/singsong-tjcrawl:ea5360c`가 GHCR에 올라갔다(패키지는 비공개 — 클러스터의 `ghcr-secret`으로 받아지는지는 미확인). 배포 https://github.com/ReviewStudy/my-k8s-platform/pull/180 (#177 위에 쌓음)은 머지 전.

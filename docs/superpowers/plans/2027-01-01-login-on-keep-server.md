# 로그인 유지·이메일 로그인 서버 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [x]`) syntax.

**Goal:** Redis가 재시작돼도 로그인이 남고, 인증된 이메일로 로그인할 수 있다.

**Architecture:** `Reissue`는 Redis에 토큰이 없으면 토큰 서명과 DB의 회원으로 다시 발급한다. 로그아웃은 토큰을 지우지 않고 `revoked`로 바꿔 둔다. 이메일은 기존 ID 토큰 검증에 provider 하나를 더한다.

**Tech Stack:** Go, gin, go-redis, golang-jwt v4, Firebase Admin Go v4. 새 의존성 없음.

**Spec:** docs/superpowers/specs/2027-01-01-login-on-keep-design.md

앱은 따로 계획한다(SingSong-Frontend 레포). 이 계획만으로 먼저 배포할 수 있고 옛 앱은 그대로 돈다.

## Global Constraints
- provider 이름 `EMAIL_KEY`, 환경 변수 `FIREBASE_PROJECT_ID`(비면 이메일 로그인만 거절).
- 발급자 `https://securetoken.google.com/<프로젝트 ID>`, 대상 `<프로젝트 ID>`, 공개키 `https://www.googleapis.com/service_accounts/v1/jwk/securetoken@system.gserviceaccount.com`, 저장 1시간.
- `email_verified`는 JSON true만, `firebase.sign_in_provider`는 `password`만.
- DB 표는 바꾸지 않는다.

## Review Focus
- 애플은 `email_verified`를 문자열 `"true"`로 보내기도 한다 → 애플 로그인이 계속 된다.
- Redis가 잠깐 죽은 동안 갱신 → 로그아웃되지 않는다.
- 로그아웃 뒤 다시 갱신 → 거절.
- 액세스 토큰을 갱신 토큰 자리에 넣음 → 거절.
- Firebase에 이미 없는 이메일 회원의 탈퇴 → 성공.

### Task 1: Redis가 비어도 갱신

**Files:** Modify `internal/handler/jwtReissue.go`, `loginV2.go`(토큰 저장 실패는 로그만), `member.go`(로그아웃·탈퇴). Test: `internal/handler/jwtReissue_test.go`

**Interfaces:** Produces `Reissue(rdb *redis.Client, db *sql.DB) gin.HandlerFunc`, `revokeRefreshToken(ctx context.Context, rdb *redis.Client, token string) error`.

- [x] 시험 `TestReissue`: 발급한 토큰으로 ① 정상 200 ② FlushDB 뒤 200이고 새 액세스 토큰의 memberId가 같음 ③ 닿지 않는 Redis로 200 ④ Logout 뒤 400 ⑤ FlushDB 뒤 로그아웃한 다음 400 ⑥ 탈퇴한 회원은 FlushDB 뒤 400 ⑦ 만료·다른 키 서명·액세스 토큰·빈 문자열은 400
- [x] 실패 확인 → 구현 → 통과 → 커밋

### Task 2: 이메일 로그인

**Files:** Modify `conf/config.go`, `internal/handler/login.go`. Test: `internal/handler/emailLogin_test.go`

- [x] 시험 `TestEmailLogin`: 인증됨+password는 200이고 첫 로그인은 isInfoRequired true, 두 번째는 false. 인증 안 됨, `"true"` 문자열, `google.com` provider, 다른 프로젝트 대상은 400. `FIREBASE_PROJECT_ID`가 비면 400. 애플 토큰의 `email_verified:"true"`는 `validateSignature`를 통과.
- [x] 실패 확인 → 구현 → 통과 → 커밋

### Task 3: 탈퇴 때 Firebase 계정 삭제

**Files:** Modify `internal/handler/member.go`, `router/router.go`, Withdraw를 부르는 시험. Test: `emailLogin_test.go`

**Interfaces:** Produces `type DeleteEmailUser func(ctx context.Context, email string) error`, `FirebaseDeleteEmailUser(app *firebase.App) DeleteEmailUser`, `Withdraw(db, rdb, deleteEmailUser)`.

- [x] 시험 `TestWithdrawEmailMember`: 이메일 회원은 삭제 함수가 그 이메일로 한 번 불린다. 함수가 실패하면 500이고 회원은 남는다. 카카오 회원은 부르지 않는다.
- [x] 실패 확인 → 구현(DB를 바꾸기 전에 부른다) → 통과 → 커밋

### Task 4: 마무리
- [x] `go vet ./...`, `go test -p 1 ./...` 전부 통과
- [ ] my-k8s-platform `charts/singsong/values.yaml`에 `FIREBASE_PROJECT_ID: singsongsangsong-a6e03`
- [ ] PR

# 외국인용 싱송 4단계: 서버 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 앱이 보낸 언어로 가입 이름·첫 보관함·푸시·취향 카드가 나오고, 코노 방 웹 화면이 다섯 언어로 보인다.

**Architecture:** 앱은 로그인과 언어 변경 때 언어를 보내고, 서버는 기기 토큰에 적어 푸시에 쓴다. 나머지 응답은 한국어 그대로 두고 앱과 방 화면이 옮긴다. 방 화면은 한국어 문장이 열쇠인 표(`web/room_text.json`)로 옮긴다.

**Tech Stack:** Go/Gin, Postgres, Redis, html/template. 새 라이브러리 없음.

**Spec:** `docs/superpowers/specs/2026-12-25-foreign-users-design.md` (4단계)

## Global Constraints

- 언어 값은 `en` `vi` `th` `id`. 없거나 다른 값이면 한국어로 보고, 옛 앱의 응답은 한 글자도 바뀌지 않는다.
- SQL은 서버보다 먼저 넣는다. 새 칸은 전부 null 허용이라 옛 서버가 그대로 돈다.
- 광고 푸시는 언어와 상관없이 제목이 `(광고)`로 시작하고 본문에 수신거부 방법이 있다.
- 사용자가 쓴 글(댓글, 게시글 제목, 전체 공지)은 옮기지 않는다.
- 비밀 값과 토큰은 로그에 남기지 않는다.

## Review Focus

- 옛 앱으로 다시 로그인: 언어가 한국어로 돌아간다(그 앱은 한국어만 있다).
- 남의 기기 토큰으로 언어 바꾸기: 아무것도 안 바뀐다.
- 공지 제목에 `%`가 있을 때: 글자가 깨지지 않는다.
- 언어 정보가 없는 요청(카카오톡 미리보기)의 방 화면: 지금처럼 한국어다.
- 방 주인 이름에 따옴표나 태그: 옮긴 화면에서도 글자로만 보인다.

### Task 1: 새 칸과 언어 받기

**Files:** Create `docs/sql/2026-12-26-app-language.sql`; Modify `schema.sql`, `internal/handler/{singWeb,deviceToken,login,loginV2,keepList}.go`, `router/router.go`; Test `internal/handler/{deviceToken,loginV2,keepList}_test.go`

**Interfaces — Produces:** `appLang(s string) string`(네 언어면 그대로, 아니면 `""`), `ActivateDeviceToken(db, deviceToken string, memberId int64, lang string)`, `firstListName(nickname string) string`, `PUT /api/v1/member/lang {deviceToken, lang}`, 칸 `member_device_token.lang varchar(5)`, `weekly_playlist.title_en varchar(20)`(보관함 이름 상한과 같게), `weekly_playlist.description_en varchar(255)`

- [ ] 실패하는 테스트: `lang:"th"`로 가입하면 이름이 영어 두 낱말이고 첫 보관함이 `My playlist`, 토큰 언어가 `th`; 언어 없이 가입하면 지금과 같은 한국어; `lang:"xx"`는 한국어; 옛 앱으로 재로그인하면 토큰 언어가 비워짐; `PUT lang`은 내 토큰만 바꾸고 `ko`는 비우고 `xx`는 400
- [ ] 구현 → 통과 → 커밋

### Task 2: 푸시 문구

**Files:** Create `internal/handler/pushText.go`; Modify `notification.go`, `revisitPush.go`; Test `notification_test.go`, `revisitPush_test.go`

**Interfaces — Consumes:** `member_device_token.lang`. **Produces:** `pushIn(lang, ko string, args ...any) string`

- [ ] 실패하는 테스트: 한 회원의 폰 두 대(ko, vi)에 댓글 푸시가 각 언어로 감; 공지는 그대로(`50% 할인`); 신곡·또래 차트 푸시가 회원이 마지막에 쓴 폰의 언어로 가고 `(광고)`와 수신거부가 있음; 네 언어에 같은 열쇠와 같은 자리표가 있음
- [ ] 구현 → 통과 → 커밋

### Task 3: 이번 주 플리 영어

**Files:** Modify `internal/game/playlist.go`, `docs/sql/2026-12-26-app-language.sql`(이미 넣은 플리 네 개의 영어); Test `internal/game/playlist_test.go`

**Interfaces — Produces:** 응답의 `titleEn`, `descriptionEn`(없으면 `""`)

- [ ] 실패하는 테스트 → 구현 → 통과 → 커밋

### Task 4: 취향 카드 언어

**Files:** Modify `internal/handler/card.go`; Test `card_test.go`

**Interfaces — Produces:** `GET /api/v1/me/card?lang=`. AI가 안 될 때의 규칙 이름은 한국어 그대로 두고 앱이 옮긴다.

- [ ] 실패하는 테스트: `?lang=th`면 AI에게 태국어로 쓰라고 하고, 한국어 캐시와 섞이지 않고, 24자·70자까지 허용; 언어가 없으면 캐시 열쇠와 안내문이 지금과 같음
- [ ] 구현 → 통과 → 커밋

### Task 5: AI에게 외국어로 묻기

**Files:** Modify `internal/airec/{query,candidates,fallback}.go`; Test 같은 폴더

- [ ] 실패하는 테스트: 한글이 없는 질문에서는 음역·연도·곡을 지우지 않음; `BTS`가 `artist_en`으로 방탄소년단을 찾음; `Spring Day`가 `name_en`으로 봄날을 찾음; 한글 질문은 지금과 같음
- [ ] 구현 → 통과 → 커밋

### Task 6: 코노 방 화면

**Files:** Create `internal/handler/web/room_text.json`; Modify `internal/handler/{singWeb,roomWeb}.go`, `web/room.html`; Test `roomWeb_test.go`

**Interfaces — Consumes:** `singLangs`. **Produces:** `pickLang(c, langs []string, none string) string`, `roomLang(c) string`

- [ ] 실패하는 테스트: 브라우저 언어별 `<html lang>`과 제목; 언어 정보가 없으면 한국어; `room.html`·`room.go`·`roomWeb.go`의 한국어 문구가 모두 네 언어에 있고 자리표가 같음; 검색·방 목록의 곡에 영어 이름이 함께 옴
- [ ] 구현 → 통과 → 브라우저에서 다섯 언어로 방 열기·곡 넣기·미션·끝내기 확인 → 커밋

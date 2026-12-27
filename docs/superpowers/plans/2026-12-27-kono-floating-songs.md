# 코노 지도에 떠다니는 노래 Implementation Plan

**Goal:** 코노 50m 안에서 부른 노래를 7일 동안 지도에 띄우고, 담아 가면 띄운 사람에게 알린다.
**Architecture:** 서버는 표 4개와 `/v1/konos/songs`. 앱은 "불렀어요" 뒤 묻는 창 하나, 지도 위 말풍선 층 하나, 기존 코노 카드에 곡 목록.
**Spec:** docs/superpowers/specs/2026-12-27-kono-floating-songs-design.md
**실행:** 한 세션에서 직접, 끝에 새 검토자 한 번.

## Global Constraints
- 50m, 7일, 코노 30곳, 코노마다 10곡, 이용 기록 6개월.
- 코노 번호는 URL·앰플리튜드·알림에 넣지 않는다.
- 새 문구는 7개 언어 모두(`translations.test.ts`).

## Review Focus
- 동의를 철회한 뒤 늦게 도착한 띄우기 → 저장되지 않는다.
- 같은 곡을 두 사람이 띄움 → 한 줄로 보이고 둘 다 알림을 받는다.
- 내 곡을 내가 담음 → 알림이 없다.
- 7일 지난 곡 → 지우기 전이라도 보이지 않고 담아 가기 알림도 없다.
- 위치를 재는 동안 지도를 움직임 → 말풍선이 옛 자리에 남지 않는다.

## Task 1: 서버 (`internal/handler/konoSong.go`, `schema.sql`, `router/router.go`, `main.go`)
- [ ] 시험 `konoSong_test.go`: 동의 없이 403, 게스트 403, 닫힌 코노 404, 띄우기·내리기, 6일 보임·8일 안 보임, 같은 곡 묶기와 mine, nearest, 담아 가기 한 번만, 철회·탈퇴·불렀어요 취소가 지움, PurgeKonoSongs.
- [ ] `KonoSongs(db)`, `PutKonoSong(db)`, `PickKonoSong(db, app)`, `GetLocationConsent(db)`, `PutLocationConsent(db)`, `PurgeKonoSongs(ctx, db) error`.
- [ ] `UnsingSong`·`Withdraw`·`pushTexts`·Sentry 본문 가리기·접속 로그 제외, main의 한 시간 청소.
- [ ] `go test -p 1 ./...` 통과, 커밋.

## Task 2: 앱 — 묻기 (`src/utils/konoSong.ts`, `src/store/useKonoSongStore.ts`, `src/components/message/KonoSongSheet.tsx`, `useSing.ts`)
- [ ] 시험: 게스트·권한 없음·50m 밖·오늘은 묻지 않기면 창이 안 뜬다. 동의 전에는 14세 체크 없이 못 누른다.
- [ ] `offerKonoSong(songId): Promise<void>`(스스로 실패를 삼킨다), 커밋.

## Task 3: 앱 — 지도 (`src/components/kono/SongBubbles.tsx`, `KonoSheet.tsx`, `KonoMapScreen.tsx`)
- [ ] 시험: 말풍선이 뜨고 누르면 곡 목록, 나도 부를래 → 담기와 알림 호출, 내 곡은 내리기, 빈 지도 버튼.
- [ ] 커밋.

## Task 4: 앱 — 설정 스위치, 번역 7개, iOS 권한 문구
- [ ] `KonoSongSettingRow`, jest·tsc·eslint 통과, 커밋.

## Task 5: 아이폰·안드로이드 화면 확인
## Task 6: `docs/legal/location-terms-ko.md`, 처리방침 수정안, 신고서 초안
## Task 7: 코드 검토, PR 둘

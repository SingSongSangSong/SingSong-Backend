# 홈에서 지난번 이어서 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 홈 "지금 부를 노래"가 최근 본 곡과 누른 장르로 채워진다.

**Architecture:** 서버가 `member_action`의 `CLICK`과 Redis의 마지막 장르로 `/v1/recommend/sing-now`를 채운다. 앱은 새 필드 `recent`를 맨 앞에 보이고 "다른 곡 보기"에서 뺀다.

**Tech Stack:** Go + Postgres + Redis, React Native + react-query

**Spec:** `docs/superpowers/specs/2026-12-27-continue-home-design.md`

## Global Constraints
- 1.8.5 앱이 그대로 동작한다: `songs`, `needsTaste`, `basis`의 뜻과 모양은 바꾸지 않는다.
- 취향 태그가 있는 회원의 `songs`와 `basis`는 지금과 같다.
- 표와 인덱스는 새로 만들지 않는다. 운영 SQL 없음.
- 앱 문장은 7개 언어 파일에 번역을 넣는다.

## Review Focus
- 본 곡이 지워졌거나 "몰라요"다 → `recent`와 씨앗에서 빠진다 (Task 2)
- Redis가 죽었다 → 장르 목록도 홈도 200으로 돈다 (Task 1, 2)
- 본 곡과 장르 목록에 같은 노래의 다른 번호가 있다 → 한 번만 나온다 (Task 2)
- 서버가 옛 버전이라 `recent`가 없다 → 지금처럼 보인다 (Task 3)
- 다음 날 백그라운드에서 앱을 다시 연다 → 새로 받는다 (Task 3)

### Task 1: 서버, 누른 장르 기억
**Files:** Create `internal/handler/lastTag.go`; Modify `internal/handler/refreshRecommendationV2.go`, `router/router.go:158`; Test `internal/handler/songsByTag_test.go`
**Produces:** `saveLastTag(ctx, rdb *redis.Client, memberID int64, tag string)`, `lastTag(ctx, rdb *redis.Client, memberID int64) string`(없거나 실패면 ""); `RefreshRecommendationV2(db, rdb)`
키 `last_tag:<memberID>`, 값은 컬럼 이름(`ballads`), 30일. 실패는 로그만. `rdb`가 nil이거나 회원 번호가 0이면 아무것도 안 한다.

- [ ] 실패하는 테스트: 1쪽이면 `ballads`가 남고 30일, 2쪽은 안 남음, 죽은 Redis에서도 200
- [ ] 구현, 테스트 통과, 커밋

### Task 2: 서버, 홈 추천 채우기
**Files:** Modify `internal/handler/singNow.go`, `internal/airec/score.go`(`seedReason` → `SeedReason`); Test `internal/handler/singNow_test.go`
**Consumes:** `lastTag`
**Produces:** 응답 `recent []AiSongResponse`(항상 배열, 최대 3, `reasons: ["최근 본 곡"]`, 최근 순)

- [ ] 실패하는 테스트: 본 곡만(`needsTaste` false, 20곡, `basis` "곡3과 비슷 · 남자 노래" 꼴), 장르만(모두 그 장르), 둘 다(번갈아, 겹침 없음), 태그 있으면 `songs`·`basis` 그대로에 `recent`만 추가, 아무것도 없으면 지금과 같음, 몰라요·지운 곡 제외, 죽은 Redis
- [ ] 구현: 태그 없음 → `SimilarToSet(recent)`과 `RecommendTags([lastTag])`를 번갈아 `DedupeKey`로 겹침을 빼고 20곡. 결과가 비면 `needsTaste` true
- [ ] `go vet ./... && go test ./... -p 1` 통과, 커밋

### Task 3: 앱
**Files:** Modify `src/utils/singNow.ts`, `src/components/module/SingNowModule.tsx`, `src/api/song-api.ts`, `src/screens/home/HomeScreen.tsx`, `src/i18n/server.ts`, 언어 파일 7개; Test `__tests__/singNow.test.tsx`
**Produces:** `mergeSingNow(keeps, recs, recent = [])`, `SingNowItem.source: 'recent' | 'recommend' | 'keep'`; `onPressSongButton` 마지막 인자 `source`

- [ ] 실패하는 테스트: 순서와 겹침, `recent` 없는 응답, "다른 곡 보기" 뒤 빠짐, 30분 지나 돌아오면 새로 받고 다시 보임, 30분 안이면 그대로, 영어 "Recently viewed", 누를 때 `source`
- [ ] 구현, `npx jest`·`npx tsc --noEmit` 통과, 커밋

### Task 4: 화면 확인
- [ ] 로컬 서버(이 브랜치)로 iOS·안드로이드에서 게스트: 처음 → 곡 보기 → 앱 다시 켜기 → "다른 곡 보기", 장르만 누른 경우
- [ ] 전체 리뷰 뒤 PR 둘. 머지·배포는 사용자가 말할 때

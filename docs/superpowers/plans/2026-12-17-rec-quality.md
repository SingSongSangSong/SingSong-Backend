# ㉯ 추천 품질 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 지금 부를 노래가 부를 성별을 지키고 기준을 보여 주며, AI 검색이 "X 말고"·"X 같은"을 알아듣는다.

**Architecture:** 서버는 `member_preference.sing_gender` 한 열과 `airec` 안의 작은 변경(필터·가산점·Query 두 칸·씨앗 하나)으로 끝낸다. 앱은 취향 시트 한 줄, 지금 부를 노래 모듈의 기준 줄·다시 부르기, preference 타입만 바꾼다.

**Tech Stack:** Go(gin, database/sql+pgx, pgvector, redis), React Native(TS, react-query, jest).

**Spec:** `docs/superpowers/specs/2026-12-17-testflight-feedback-design.md` — "㉯ 추천 품질"

## Global Constraints

- 약속 이름: 열 `member_preference.sing_gender varchar(10)`(`male`|`female`|`any`|NULL), JSON `singGender`, Go `airec.Pref.SingGender`. ㉰가 그대로 쓴다.
- 옛 앱 호환: 응답은 필드 추가만. PUT에 `singGender`가 없거나 null이면 기존 값 유지.
- 성별 필터가 켜지면(`male`/`female`) 혼성은 남기고 반대 성별·모름(NULL, "알 수 없음", 빈 값)은 뺀다.
- 효과 성별 = 저장된 `sing_gender`, 없으면 토큰 성별(`MALE`→male, `FEMALE`→female), 둘 다 없으면 필터 없음.
- AI 검색(`Recommend`)은 거르지 않는다. 문장에 성별이 없을 때만 효과 성별 곡에 +0.03.
- 새 의존성 없음. 공개 레포: 비밀값·운영 데이터·사용자 문장 금지.
- 테스트 DB: 로컬 docker `singsong-pgvector` 55435의 **`singsong_rec`** DB(다른 세션과 분리), redis 56379. 비밀번호는 docker inspect에서 읽고 출력하지 않는다.
- `HomeScreen` 순서·`AiLlmScreen`(㉮), 탭·보관함·`SearchScreen`(㉰)은 건드리지 않는다. `airec/similar.go`는 ㉰ 몫.

## Review Focus

- 성별 필터 + 태그 곡이 적을 때: 빈 목록이 아니라 있는 만큼 나온다 → Task 2 `TestRecommendTagsSingGender`(혼성 포함·모름 제외).
- 옛 앱이 `singGender` 없이 PUT: 저장된 성별이 지워지지 않는다 → Task 1 `TestPreferenceSingGender`.
- 애플·게스트(토큰 성별 없음): GET 기본값 null, 필터 없음, 그래도 개인 벡터 계산 → Task 1·3.
- Gemini가 `artists`와 `exclude_artists`에 같은 가수를 넣음: 그 가수 0곡 → Task 4 빅뱅 테스트가 일부러 `artists`에도 넣는다.
- 좋아하는 가수 곡에 임베딩이 없음: 빈 결과가 아니라 그 가수의 장르·성별 곡 → Task 4 `TestRecommendLikeArtistWithoutEmbeddings`.

---

### Task 1: sing_gender 열 + preference API

**Files:** Create `docs/sql/2026-12-17-sing-gender.sql`(기존 `2026-12-14-preference-tags.sql` 모양, `add column if not exists`). Modify `schema.sql`, `internal/airec/score.go`(Pref), `internal/airec/recommend.go`(LoadPref), `internal/handler/memberPreference.go`. Test `internal/handler/memberPreference_test.go`, `internal/airec/score_test.go`.

**Interfaces — Produces:** `Pref.SingGender string`; `func (p Pref) EffectiveSingGender(tokenGender string) string` → `"male"|"female"|"any"|""`; `func SingGenderOK(want, artistGender string) bool`(want가 male/female일 때만 거름, 같은 성별·"혼성" 통과); 응답 `singGender *string`, `singGenderChosen bool`; 요청 `singGender *string`.

- [ ] 테스트 `TestPreferenceSingGender`: 토큰 MALE 회원 GET → `singGender:"male", singGenderChosen:false`; PUT `{"singGender":"female"}` → GET `female, true`; 옛 앱 PUT `{"vocalRange":"low","preferEasy":null}` → 여전히 `female`; PUT `{"singGender":"robot"}` → 400; 토큰 성별 없음 GET → `singGender:nil`. 기존 RoundTrip 기대 맵에 두 필드 추가. `TestSingGenderOK` 표 테스트.
- [ ] 실패 확인 → 구현(PUT `sing_gender = coalesce($5, member_preference.sing_gender)`) → 통과 → 커밋.

### Task 2: 지금 부를 노래 성별 필터 + basis

**Files:** Modify `internal/airec/query.go`(Query `SingGender string` — 필터 전용: 점수·이유·완화 없음), `internal/airec/candidates.go`(conditionQuery: `allHard`와 무관하게 `s.artist_gender = any(['남성'|'여성','혼성'])`), `internal/airec/recommend.go`(RecommendTags가 pref를 읽어 효과 성별을 Query에 넣음 → ㉰가 RecommendTags를 써도 자동 적용), `internal/handler/singNow.go`(`Basis string json:"basis"`). Test `internal/airec/recommend_test.go`, `internal/handler/singNow_test.go`.

**Produces:** basis 형식 = 태그 라벨 `·` 연결 + (효과 성별 male/female이면) ` · 남자 노래`/` · 여자 노래` + (살아 있는 보관곡이 있으면) ` · 보관한 곡 포함`. 예 `"발라드·이별 · 남자 노래 · 보관한 곡 포함"`.

- [ ] 테스트 `TestRecommendTagsSingGender`: ballads 남성 10·여성 10·혼성 2·NULL 3·"알 수 없음" 1, User{Gender:"MALE"} → 12곡 모두 남성/혼성; 저장 `any` → 필터 없음. `TestSingNowBasis`: 위 예 문자열 그대로.
- [ ] 실패 확인 → 구현 → 통과 → 커밋.

### Task 3: 익명 개인 벡터 + AI 검색 성별 가산점

**Files:** Modify `internal/airec/candidates.go`(personalVector의 `anonymous()` 조건 제거; enrich는 또래 점수만 익명이면 건너뜀), `internal/airec/recommend.go`(scorePool이 `pref.SingGender`를 효과 성별로 채운 뒤 ScoreAll), `internal/airec/score.go`(ScoreAll: `q.Gender == ""`이고 want가 male/female이며 `SingGenderOK` → +0.03).

- [ ] 테스트 `TestPersonalVectorAnonymous`(성별·출생연도 없는 회원의 행동 3개 → PersonalSim ≥ 0.99, GroupActions 0), `TestScoreSingGenderBonus`(남성 = 여성 + 0.03; q.Gender 있으면 같음).
- [ ] 실패 확인 → 구현 → 통과 → 커밋.

### Task 4: ExcludeArtists · LikeArtists · 캐시 키

**Files:** Modify `internal/airec/query.go`(Query 두 칸, HasConditions, 스키마 `exclude_artists`·`like_artists`, 시스템 문장 규칙, ParseCached: 둘 다 resolveArtists — Exclude는 원래 이름도 유지, Like·Exclude 이름은 Artists에서 뺌, 키 `airec:q2:`), `internal/airec/fallback.go`(말고/빼고/제외/아닌 → 찾은 가수를 ExcludeArtists로, Artists 비움; 같은 문장에 비슷/같은/스타일/느낌/분위기 → LikeArtists에도), `internal/airec/candidates.go`(`addLikeArtistCandidates`: 가수별(최대 3) 인기 상위 10곡 임베딩 `avg` → HNSW 이웃 semLimit개, Exclude 가수는 SQL에서 제외, SeedSim·SeedTitle=가수 이름; 임베딩 없으면 그 가수의 가장 흔한 장르(첫 부분)·성별로 `addConditionCandidates`), `internal/airec/recommend.go`(Recommend에서 호출, scorePool 뒤 Exclude 가수 곡 제거 — 소문자 포함 비교).

- [ ] 테스트 `TestRecommendLikeButNotArtist`: 빅뱅 20곡(축0), 비슷한 다른 가수 15곡(축0 기울기 0.2), 먼 곡 15곡; Gemini 고정 `{"artists":["빅뱅"],"like_artists":["빅뱅"],"exclude_artists":["빅뱅"]}`, 문장 "빅뱅 좋아하는데 빅뱅은 아닌 비슷한 분위기" → 빅뱅 0곡, 결과 ≥10, 상위 5곡 비슷한 가수, 이유 "빅뱅과 비슷". `TestRecommendLikeArtistWithoutEmbeddings`. `TestFallbackExcludeArtist`. `TestParseWithGeminiLikeExclude`. 캐시 테스트 키 `airec:q2:*`.
- [ ] 실패 확인 → 구현 → 통과 → 커밋.

### Task 5: 앱 (`~/Downloads/singsong-rec`, 브랜치 `claude/rec-quality`)

**Files:** `src/types/userInfo.ts`(`SingGender`, MemberPreference `singGender?`·`singGenderChosen?`), `src/api/member-api.ts`(PUT에 singGender 있으면 넣음), `src/hooks/usePreference.ts`, `src/api/song-api.ts`(`basis?`), `src/components/message/PreferenceSheet.tsx`(맨 위 "주로 부르는 노래" 칩 `pref-sing-male|female|any`, 서버 값 미리 선택, 골랐을 때만 onSave에 `singGender`), `src/components/module/SingNowModule.tsx`(머리글 아래: `singGenderChosen===false`면 "남자/여자 노래 고르기" 링크 → 시트, 아니면 basis; "다른 곡 보기" → 다시 부름).

- [ ] 테스트(시트 문구·미리 선택·키 생략, 모듈 basis·링크·다시 부르기) → `npx jest`, `npx tsc --noEmit` → 커밋.

### Task 6: 검증·PR

- [ ] `go build ./... && go vet ./internal/...`, `go test -p 1 ./...`(테스트 DB env).
- [ ] 로컬 서버 `go run .`(:8080) + 안드로이드 에뮬레이터로 시트·기준 줄·다른 곡 보기 확인.
- [ ] 서버 PR(master), 앱 PR(main). 머지·운영 SQL·배포 안 함.

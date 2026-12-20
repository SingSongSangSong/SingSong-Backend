# 광고 수익화 (AdMob) + AI 추천 하루 5회 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** AI 추천을 회원당 하루 5회 무료(초과분은 보상형 광고로 +3)로 바꾸고, 앱에 AdMob 배너·전면·보상형 광고를 노래방 흐름을 피해 붙인다.

**Architecture:** 백엔드는 Redis 일일 카운터(기존 `kakaoLimit.go` 방식)로 AI 요청 수를 세고, 한도 초과는 200 + `limited:true`로 알린다. 제한은 env `AI_DAILY_FREE`(기본 0=끔)로 켠다. 앱은 `react-native-google-mobile-ads` 하나로 광고 세 종류를 `src/components/ads/`에 모아 두고, Remote Config `ads_enabled`로 끌 수 있게 한다.

**Tech Stack:** Go/Gin + go-redis (백엔드, 이 레포), React Native 0.88 + `react-native-google-mobile-ads` + `@react-native-firebase/remote-config` + `react-native-permissions` (앱, `~/Downloads/프로젝트/SingSong-Frontend`).

**Spec:** `docs/superpowers/specs/2026-12-20-ads-monetization-design.md`

## Global Constraints

- 하루 = KST 자정 기준. 무료 횟수 = env `AI_DAILY_FREE` (미설정·0 = 제한 끔, 출시 때 5).
- 광고 보상: 1번에 +3회, 하루 최대 3번(하루 최대 5+9=14회).
- 한도 초과 응답: HTTP 200, `songs: []`, `message: "오늘 AI 추천 5번을 다 썼어요"`, `limited: true`, `canWatchAd: bool`. Gemini 호출 없음.
- 횟수 확인 중 Redis 오류는 허용(fail-open) + `log.Printf` + `pkg.SendToSentryWithStack`.
- 기존 응답 필드는 바꾸지 않는다(옛 앱 호환). 새 필드는 모두 `omitempty`.
- 개발 빌드(`__DEV__`)는 항상 `TestIds`. 실제 광고 단위 ID는 `react-native-config` env에만.
- 광고 없음: 검색 탭·검색 결과·코노지도. 전면은 게임 결과를 **떠날 때**만, 간격 `interstitial_min_interval_sec`(기본 180).
- 어떤 광고 실패도 원래 동작을 막지 않는다(배너는 높이 0, 전면은 건너뜀, 보상형은 광고 없이 보너스).
- 앱 릴리스 빌드는 ASCII 경로에 복사해서(한글·`.claude` 경로에서 Metro 실패 — 메모 `singsong-android-release-build`).
- 앱 레포 작업은 그 레포 안 `.claude/worktrees/<이름>` 워크트리에서.

## Review Focus

1. KST 자정 경계: UTC 15:00 직전·직후 요청이 다른 날로 세어져야 한다 → Task 1 `TestAiQuotaResetsAtKSTMidnight`.
2. 보상형 광고를 끝까지 안 보고 닫음: 보너스도 재검색도 없어야 한다 → Task 6 `runRewardedBonus` 'closed' 케이스.
3. 광고 SDK 초기화 전이거나 `ads_enabled=false`: 배너가 빈 칸으로 자리를 차지하면 안 된다 → Task 4 `InlineBanner` 비활성 테스트.
4. 제한 꺼짐(env 미설정): 카운트도 안 하고 `remaining`·`limited`가 응답에 없어야 한다(옛 앱과 같은 응답) → Task 2 `TestAiRecommendNoLimitByDefault`.
5. Redis 장애: AI 추천은 그대로 동작 → Task 1 `TestAiQuotaRedisDownAllows`.

---

## 백엔드 (이 레포)

### Task 1: AI 일일 횟수 카운터

**Files:**
- Create: `internal/handler/aiQuota.go`
- Test: `internal/handler/aiQuota_test.go`

**Interfaces:**
- Consumes: `konoKST`, `kakaoCount(ctx, rdb, key, ttl) (int64, bool)` (`kakaoLimit.go`).
- Produces:
  - `const aiBonusPerAd = 3`, `const aiMaxAdsPerDay = 3`
  - `func aiDailyFree() int` — `strconv.Atoi(os.Getenv("AI_DAILY_FREE"))`, 오류·음수면 0.
  - `type aiQuota struct { Allowed bool; Remaining int; CanWatchAd bool }`
  - `func aiQuotaUse(ctx context.Context, rdb *redis.Client, memberID int64, now time.Time, free int) (q aiQuota, ok bool)` — `ok=false`는 Redis 오류(호출자가 허용 + Sentry).
  - `func aiBonusGrant(ctx context.Context, rdb *redis.Client, memberID int64, now time.Time, free int) (granted bool, remaining int, ok bool)`

키: `airec:quota:{memberID}:{yyyymmdd}`(INCR), `airec:bonus:{memberID}:{yyyymmdd}`(광고 본 횟수, INCR). 둘 다 TTL 48h, 날짜는 `now.In(konoKST)`. 한도 = `free + bonus*aiBonusPerAd`. `Allowed = used <= 한도`, `Remaining = max(한도-used, 0)`, `CanWatchAd = bonus < aiMaxAdsPerDay`. `aiBonusGrant`는 bonus를 INCR해서 `> aiMaxAdsPerDay`면 granted=false(되돌리지 않아도 됨), `remaining`은 used 키를 GET(없으면 0)해서 계산. 맨 위에 `// shortcut: 보상은 클라이언트를 믿음, 보너스 남용이 보이면 AdMob SSV로` 주석.

- [ ] **Step 1: 실패하는 테스트 작성** (`pkg.NewTestRedis(t)`, `kakaoLimit_test.go` 방식)

```go
func TestAiQuotaFreeThenLimited(t *testing.T) // free=5: 1~5번 Allowed, Remaining 4..0; 6번 !Allowed, CanWatchAd=true
func TestAiBonusAddsThree(t *testing.T)       // 5번 쓴 뒤 aiBonusGrant → granted, remaining 3; 그 뒤 3번 Allowed, 4번째 !Allowed
func TestAiBonusMaxThreePerDay(t *testing.T)  // grant 3번 true, 4번째 false; 그 뒤 aiQuotaUse(...).CanWatchAd == false
func TestAiQuotaResetsAtKSTMidnight(t *testing.T) // now=2026-12-20 14:59 UTC로 5번 소진 → 15:00 UTC(다음날 KST)에 Allowed, Remaining 4
func TestAiQuotaRedisDownAllows(t *testing.T) // redis.NewClient(localhost:1): ok == false
func TestAiDailyFree(t *testing.T)            // t.Setenv: ""→0, "5"→5, "x"→0, "-1"→0
func TestAiQuotaSetsTTL(t *testing.T)         // 두 키 TTL > 0
```

- [ ] **Step 2: 실패 확인** — `go test ./internal/handler -run 'TestAiQuota|TestAiBonus|TestAiDailyFree' -v` → 컴파일 실패(undefined).
- [ ] **Step 3: `aiQuota.go` 구현** (위 Interfaces 그대로).
- [ ] **Step 4: 통과 확인** — 같은 명령 → PASS.
- [ ] **Step 5: 커밋** — `git commit -m "feat(ai): 회원당 하루 AI 추천 횟수 카운터"`

### Task 2: AI 추천에 한도 적용 + 광고 보너스 API

**Files:**
- Modify: `internal/handler/functionCallingWithTypesRecommendation.go` (응답 구조체, 핸들러 빈 문장 검사 직후)
- Create: `internal/handler/aiBonus.go`
- Modify: `router/router.go:138` 옆에 라우트 추가
- Test: `internal/handler/aiRecommend_test.go`, `internal/handler/aiBonus_test.go`

**Interfaces:**
- Consumes: Task 1 전부.
- Produces:
  - `FunctionCallingWithTypesResponse`에 필드 추가: `Limited bool \`json:"limited,omitempty"\``, `CanWatchAd bool \`json:"canWatchAd,omitempty"\``, `Remaining *int \`json:"remaining,omitempty"\``
  - `func AiBonus(rdb *redis.Client) gin.HandlerFunc` → 200 `{ "granted": bool, "remaining": int }`; `aiDailyFree()==0`이면 `granted:true, remaining:0`(제한 꺼짐이면 아무것도 안 셈).
  - 라우트: `recommendV2.POST("/recommendation/ai-bonus", middleware.AuthMiddleware(db), handler.AiBonus(rdb))`

핸들러: 빈 문장 400 검사 뒤 `free := aiDailyFree()`; `free > 0 && rdb != nil`이면 `aiQuotaUse`. `ok=false` → 로그 + Sentry, 계속 진행. `!Allowed` → `pkg.BaseResponse(c, 200, "success", FunctionCallingWithTypesResponse{Songs: []AiSongResponse{}, Message: "오늘 AI 추천 5번을 다 썼어요", Limited: true, CanWatchAd: q.CanWatchAd})` 후 return(Gemini·로그 insert 없음). 성공 응답엔 한도가 켜져 있고 ok일 때만 `Remaining: &q.Remaining`. 문구의 "5"는 `free` 값으로 만든다(`fmt.Sprintf("오늘 AI 추천 %d번을 다 썼어요", free)`).

- [ ] **Step 1: 실패하는 테스트 작성** — `callAi`는 같은 rdb를 여러 번 쓰도록 `callAiWith(t, db, rdb, id, body)`로 바꾸고 기존 `callAi`는 그걸 부르게 한다.

```go
func TestAiRecommendNoLimitByDefault(t *testing.T) // env 없음: 7번 다 songs 있음, d에 "remaining"·"limited" 키 없음, Redis에 airec:quota:* 키 없음
func TestAiRecommendLimited(t *testing.T)          // t.Setenv("AI_DAILY_FREE","5"): 1번째 remaining==4; 6번째 code 200, limited==true, canWatchAd==true, songs 빈 배열, message=="오늘 AI 추천 5번을 다 썼어요"; llm_search_log 행 5개(insert가 고루틴이라 `TestAiRecommendLogsSearch`처럼 폴링)
func TestAiBonusEndpoint(t *testing.T)             // env 5: 6번 호출 → AiBonus → granted true, remaining 3 → 다음 callAi songs 있음
func TestAiBonusFourthRefused(t *testing.T)        // AiBonus 4번째 granted false
```

- [ ] **Step 2: 실패 확인** — `go test ./internal/handler -run 'TestAiRecommend|TestAiBonus' -v` → FAIL.
- [ ] **Step 3: 핸들러·`aiBonus.go`·라우트 구현.** `AiBonus`에 swag 주석(`@Router /v2/recommend/recommendation/ai-bonus [post]`)은 기존 핸들러 형식대로.
- [ ] **Step 4: 전체 테스트** — `go test ./...` → PASS. `router/removed_routes_test.go`가 새 라우트로 깨지면 그 테스트 의도대로 맞춘다.
- [ ] **Step 5: 커밋 → PR** — `git commit -m "feat(ai): AI 추천 하루 무료 횟수 + 광고 보너스 API (env로 켬, 기본 꺼짐)"`. PR 생성까지. 머지는 사용자가 "머지해"라고 할 때. 머지 후 배포·`/api/v1/version/` 200 확인(CI가 죽어 있으면 전역 CLAUDE.md의 수동 배포 절차). **env는 아직 안 켠다** — Task 7.

---

## 앱 (`~/Downloads/프로젝트/SingSong-Frontend`, 워크트리 `.claude/worktrees/ads`, 브랜치 `claude/ads`)

### Task 3: AdMob SDK 설치·초기화

**Files:**
- Modify: `package.json` (`react-native-google-mobile-ads` 추가), `app.json`, `ios/Podfile.lock`, `.env.example`, `jest.setup.js`
- Create: `src/components/ads/adsConfig.ts`
- Modify: `src/hooks/useInit.ts` (Remote Config 기본값 + 광고 초기화)
- Test: `__tests__/adsConfig.test.ts`

**Interfaces:**
- Produces (`adsConfig.ts`):
  - `type AdKind = 'banner' | 'interstitial' | 'rewarded'`
  - `function adUnitId(kind: AdKind): string` — `__DEV__`면 `TestIds.BANNER|INTERSTITIAL|REWARDED`, 아니면 `Config.ADMOB_{BANNER|INTERSTITIAL|REWARDED}_{IOS|ANDROID}`(Platform.OS로).
  - `function adsEnabled(): boolean` — Remote Config `ads_enabled` 값.
  - `function interstitialMinIntervalSec(): number` — Remote Config, 기본 180.
  - `function useAdsReady(): boolean` + `function markAdsReady(): void` — 초기화 끝났는지(zustand 또는 모듈 상태 + 구독; `src/store`의 기존 패턴을 따른다).
  - `async function initAds(): Promise<void>` — `adsEnabled()`가 false면 끝. iOS면 `react-native-permissions`의 `request(PERMISSIONS.IOS.APP_TRACKING_TRANSPARENCY)` → `AdsConsent.gatherConsent()`(오류 무시) → `mobileAds().initialize()` → `markAdsReady()`. 어느 단계 실패도 throw하지 않고 로그만.

`app.json`에 `"react-native-google-mobile-ads": { "android_app_id": "ca-app-pub-3940256099942544~3347511713", "ios_app_id": "ca-app-pub-3940256099942544~1458002511", "user_tracking_usage_description": "맞춤 광고를 보여 드리기 위해 사용해요. 거부해도 앱은 그대로 쓸 수 있어요.", "sk_ad_network_items": [<Google 문서의 SKAdNetwork 목록>] }` — 앱 ID는 Google 샘플 값으로 시작하고 Task 7에서 실제 값으로 바꾼다. `.env.example`에 `ADMOB_*` 6개 키(빈 값). `useInit.ts` Remote Config `defaultConfig`에 `ads_enabled: true`, `interstitial_min_interval_sec: 180` 추가, `fetchAndActivate` 뒤 `initAds()`를 await 없이 부른다(시작을 늦추지 않게). `jest.setup.js`에 `react-native-google-mobile-ads` 목(TestIds 문자열, `BannerAd` = View, `InterstitialAd/RewardedAd.createForAdRequest` = 이벤트 목, `mobileAds` = initialize resolve).

- [ ] **Step 1: 실패하는 테스트** — `__tests__/adsConfig.test.ts`: `adUnitId('banner') === TestIds.BANNER` (jest는 `__DEV__` true); `interstitialMinIntervalSec()`는 Remote Config 목이 `'90'`이면 90, 숫자 아니면 180. (`@react-native-firebase/remote-config` 목이 `jest.setup.js`에 없으면 같이 추가)
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/adsConfig.test.ts` → FAIL.
- [ ] **Step 3: 설치·구현** — `npm i react-native-google-mobile-ads`, `cd ios && pod install`, 위 파일들.
- [ ] **Step 4: 확인** — `npx jest` 전체 PASS, `npx tsc --noEmit` 오류 없음, iOS 시뮬레이터 빌드·실행 시 ATT 팝업 뜨고 크래시 없음, 안드로이드 디버그 빌드 실행 크래시 없음.
- [ ] **Step 5: 커밋** — `git commit -m "feat(ads): AdMob SDK 설치·초기화 (ATT·UMP·Remote Config 스위치)"`

### Task 4: 인라인 배너 + 4곳 배치

**Files:**
- Create: `src/components/ads/InlineBanner.tsx`
- Modify: `src/screens/home/HomeScreen.tsx` (ScrollView 섹션 사이, 첫 화면 아래), `src/screens/song/SongScreen.tsx` (연관곡 `FlatList`의 `ListFooterComponent`), `src/screens/keep/KeepScreen.tsx` (목록 끝), `src/screens/playground/PlaygroundScreen.tsx` (세 칸 아래)
- Test: `__tests__/inlineBanner.test.tsx`

**Interfaces:**
- Consumes: `adUnitId('banner')`, `useAdsReady()`, `adsEnabled()` (Task 3).
- Produces: `function InlineBanner(): JSX.Element | null` — 준비 안 됐거나 꺼져 있으면 `null`. `BannerAd`(`BannerAdSize.ANCHORED_ADAPTIVE_BANNER`)를 렌더하고 `onAdFailedToLoad`면 `null`로 접힌다. 위아래 여백은 주변 카드 간격과 같게.

- [ ] **Step 1: 실패하는 테스트** — `adsReady=false`면 렌더 결과 null; `ads_enabled=false`면 null; 준비됨이면 BannerAd 있음; BannerAd 목의 `onAdFailedToLoad` 호출 후 null.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/inlineBanner.test.tsx` → FAIL.
- [ ] **Step 3: 구현·배치** (4곳 각각 한 줄 `<InlineBanner />`). 검색 탭·검색 결과·코노지도·AI 화면에는 넣지 않는다.
- [ ] **Step 4: 확인** — jest PASS, 시뮬레이터에서 4곳에 테스트 배너가 보이고 검색 탭엔 없음(스크린샷).
- [ ] **Step 5: 커밋** — `git commit -m "feat(ads): 홈·곡 상세·보관함·놀이터 인라인 배너"`

### Task 5: 게임 결과 전면 광고

**Files:**
- Create: `src/components/ads/interstitial.ts`
- Modify: `src/screens/playground/WorldcupResultScreen.tsx`, `QuizResultScreen.tsx`, `RouletteScreen.tsx`, `LadderScreen.tsx`
- Test: `__tests__/interstitial.test.ts`

**Interfaces:**
- Consumes: `adUnitId('interstitial')`, `adsEnabled()`, `useAdsReady`의 상태, `interstitialMinIntervalSec()` (Task 3).
- Produces:
  - `function shouldShowInterstitial(lastShownAt: number | null, now: number, minSec: number): boolean` — null이면 true, 아니면 `now - lastShownAt >= minSec*1000`.
  - `function maybeShowInterstitial(): void` — 꺼짐·미준비·미로드·간격 미달이면 아무것도 안 함. 띄우면 `lastShownAt` 기록, 닫히면 다음 광고 미리 로드. 처음 로드는 광고 초기화 직후.

결과 화면 두 곳은 `navigation.addListener('beforeRemove', maybeShowInterstitial)`(내비게이션을 막지 않음). 룰렛은 `result`가 한 번이라도 나왔을 때, 사다리는 `shown.length > 0`일 때만 화면을 떠나며 호출.

- [ ] **Step 1: 실패하는 테스트** — `shouldShowInterstitial(null, 0, 180) === true`; `(1000, 1000+179_999, 180) === false`; `(1000, 1000+180_000, 180) === true`; 광고 목이 loaded=false면 `maybeShowInterstitial()`가 `show`를 안 부름.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/interstitial.test.ts` → FAIL.
- [ ] **Step 3: 구현·4화면 연결.**
- [ ] **Step 4: 확인** — jest PASS. 시뮬레이터: 월드컵 결과에서 뒤로 → 테스트 전면 광고, 3분 안에 퀴즈 결과에서 뒤로 → 광고 없음, 결과 화면에 들어갈 때는 광고 없음.
- [ ] **Step 5: 커밋** — `git commit -m "feat(ads): 게임 결과를 떠날 때 전면 광고 (3분 간격)"`

### Task 6: AI 추천 한도 시트 + 보상형 광고

**Files:**
- Create: `src/components/ads/rewarded.ts`, `src/components/ads/AiLimitSheet.tsx`
- Modify: `src/types/songs.ts:44` (`LlmSongResponse.data`에 `limited?: boolean; canWatchAd?: boolean; remaining?: number`), `src/api/song-api.ts` (`postAiBonus`), `src/hooks/useAiLlm.ts` (`onSuccess`), `src/screens/llm/AiLlmScreen.tsx` ("오늘 N번 남음")
- Test: `__tests__/rewardedBonus.test.ts`

**Interfaces:**
- Consumes: `adUnitId('rewarded')`, `adsEnabled()`, adsReady (Task 3); 서버 `POST v2/recommend/recommendation/ai-bonus` → `{data: {granted: boolean; remaining: number}}` (Task 2).
- Produces:
  - `function showRewarded(): Promise<'earned' | 'closed' | 'unavailable'>` — 꺼짐·미준비·로드 실패(로드 대기 최대 5초)면 `'unavailable'`. `EARNED_REWARD` 받고 닫히면 `'earned'`, 보상 없이 닫히면 `'closed'`.
  - `async function postAiBonus(): Promise<{granted: boolean; remaining: number}>`
  - `async function runRewardedBonus(show: () => Promise<'earned'|'closed'|'unavailable'>, grant: () => Promise<{granted: boolean}>): Promise<'retry' | 'cancelled' | 'refused'>` — `'closed'`→`'cancelled'`(grant 안 부름); `'earned'`·`'unavailable'`→ grant → granted면 `'retry'`, 아니면 `'refused'`.
  - `AiLimitSheet` props: `{visible: boolean; canWatchAd: boolean; onWatch: () => void; onClose: () => void}`. `canWatchAd`면 "오늘 무료 5번을 다 썼어요" + 버튼 "광고 보고 3번 더"; 아니면 "내일 다시 써 주세요"만. 기존 시트 컴포넌트 스타일을 따른다.

`useAiLlm.onSuccess`: `tempData.data.limited`면 결과 화면으로 가지 않고 시트를 연다(마지막 문장 보관). `onWatch` → `runRewardedBonus(showRewarded, postAiBonus)` → `'retry'`면 보관한 문장으로 `runSearchRef.current(sentence)`; `'refused'`면 시트를 `canWatchAd=false`로; `'cancelled'`면 시트 닫기만. `remaining`이 오면 상태에 두고 `AiLlmScreen` 입력창 아래에 "오늘 {remaining}번 남음"(작은 회색 글씨, undefined면 안 보임).

- [ ] **Step 1: 실패하는 테스트** — `runRewardedBonus`: closed → 'cancelled' & grant 미호출; earned+granted → 'retry'; unavailable+granted → 'retry'; earned+!granted → 'refused'.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/rewardedBonus.test.ts` → FAIL.
- [ ] **Step 3: 구현.**
- [ ] **Step 4: 확인** — jest 전체 PASS, `npx tsc --noEmit`. 로컬 백엔드(`AI_DAILY_FREE=5`)에 붙여 시뮬레이터에서: 5번 검색 → "N번 남음"이 4→0으로 줄어듦, 6번째 시트 → 테스트 보상형 끝까지 보기 → 같은 문장 결과, 보상형 도중 닫기 → 검색 안 함, 보너스 3번 뒤 "내일 다시".
- [ ] **Step 5: 커밋 → PR** — `git commit -m "feat(ads): AI 추천 하루 한도 시트 + 보상형 광고로 3번 더"`. 앱 PR 생성까지(Task 3~6 한 PR).

---

### Task 7: 실제 광고 ID 넣고 출시 → 한도 켜기

사용자 단계가 끼어 있어 순서대로. Claude가 못 하는 것(계정·동의·결제)은 사용자에게 요청한다.

- [ ] **Step 1 (사용자):** AdMob 계정, 앱 2개(iOS `6847138552`, 안드로이드 `com.singsongsangsong_frontend`), 광고 단위 6개 생성 → 앱 ID 2개·단위 ID 6개 전달. 수익 받을 결제 정보 등록.
- [ ] **Step 2:** `app.json` 앱 ID를 실제 값으로, 릴리스 `.env`에 `ADMOB_*` 6개(레포에 커밋하지 않음). `app-ads.txt` 내용(`google.com, pub-XXXX, DIRECT, f08c47fec0942fa0`) 준비 → 스토어 개발자 웹사이트 도메인 루트에 올릴 위치를 사용자와 정한다.
- [ ] **Step 3 (사용자):** App Store 개인정보 라벨(광고 ID·사용 데이터, 추적), Play Console "광고 포함" + 데이터 보안(광고 ID) 갱신.
- [ ] **Step 4:** 릴리스 빌드(ASCII 경로 복사본에서), 실기기에서 실제 광고 노출 확인(**광고 누르지 않기**), 스토어 제출.
- [ ] **Step 5:** 새 버전이 두 스토어에 공개되면 my-k8s-platform `argocd-apps/charts/singsong/values.yaml` env에 `AI_DAILY_FREE: "5"` 추가 PR(그 레포 CLAUDE.md 먼저 읽기, 머지는 사용자 지시 때) → 롤아웃 후 실제 계정으로 6번째 요청이 `limited:true`인지 확인 → Remote Config `forceUpdateVersion`/`forceUpdateVersionForIOS`를 새 버전으로(사용자).

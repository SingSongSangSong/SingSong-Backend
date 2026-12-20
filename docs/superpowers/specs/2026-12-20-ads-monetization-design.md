# 광고 수익화 (AdMob) + AI 추천 하루 5회

날짜: 2026-12-20. 앱: SingSong-Frontend (React Native 0.88, iOS·안드로이드). 백엔드: 이 레포.

## 왜

iOS·안드로이드 출시에 광고를 붙인다. **1차 목표는 서버·AI 비용을 광고로 메우는 것**이고, 사용자가 늘면 그때 수익을 더 고민한다(사용자). 다만 "배너라도 좀 더 붙여서 조금 더 벌고 싶다"(사용자).

조건: 노래방 안에서 다음 곡을 급히 찾는 흐름을 방해하지 않는다.

조사해 보니(2026-12-20):
- AI 추천(`POST /api/v2/recommend/recommendation/functionCallingWithTypes`)은 문장 하나당 Gemini flash-lite를 한 번 부르고 같은 문장은 Redis에 24시간 캐시한다(`internal/airec/query.go` `ParseCached`). 1회 비용은 1원도 안 되는 수준(어림). 회원별 횟수 제한은 없다.
- 최근 30일 고유 사용자 38명, 하루 0~11명(Amplitude). 아직 출시 전 수준.
- 국내 배너 단가는 낮다(1,000회 노출에 1천 원 안팎, 어림). 수익은 전면·보상형이 낸다.

## 목표

- AI 추천: 회원당 **하루(KST) 5회 무료**. 6회째부터 "광고 보고 더 쓰기"로 보상형 광고를 보면 추가 횟수를 준다(사용자 결정).
- 배너: 스크롤 안에 카드처럼 끼운다. 노래방에서 급하게 쓰는 화면(검색)엔 없다.
- 전면 광고: 놀이터 게임 결과를 **본 뒤 나갈 때**만, 최소 3분 간격.
- 광고 SDK: AdMob (`react-native-google-mobile-ads`) 하나로 배너·전면·보상형, iOS·안드로이드.
- 광고를 앱 업데이트 없이 끌 수 있다(Remote Config).

## 하지 않는 것

- 하단 고정 배너(안 A): 떠 있는 탭바와 어색하고 검색 중에도 화면을 차지. 버림(사용자가 B 고름).
- 앱 열기 광고, 곡 상세 진입 전면 광고(안 C): 노래방 흐름을 끊음. 버림.
- 카카오 AdFit: 보상형 없음, RN 공식 SDK 없음.
- 네이티브 광고(곡 카드처럼 생긴 광고), 미디에이션, 광고 제거 유료 상품: 사용자가 생기면 다시 본다.
- AdMob 서버 측 보상 검증(SSV): 아래 "보상 지급" 참고. 지금은 안 함.

## 이러면 실패

- 노래방에서 검색 → 곡 상세 → 번호 확인 중에 전면 광고가 뜬다 → 전면은 게임 결과 화면을 떠날 때만. 검색에는 광고 없음, 곡 상세는 맨 아래 연관곡 목록 끝에만 배너.
- 결과를 보기도 전에 광고가 결과를 가린다 → 결과 화면에 들어갈 때가 아니라 떠날 때 띄운다.
- 광고가 안 불러와져서(로딩 실패·광고 없음) 빈 칸이 남거나 게임 결과에서 못 나간다 → 배너는 실패하면 칸 자체를 접는다. 전면은 준비 안 됐으면 그냥 건너뛴다. 보상형은 준비 안 됐으면 "지금은 광고가 없어요, 내일 다시" 안내. 어떤 광고 실패도 원래 동작을 막지 않는다.
- AI 5회 제한 때문에 Redis 장애 때 AI 추천 전체가 죽는다 → 횟수 확인에서 Redis 오류는 **허용**(fail-open)하고 로그·Sentry로 보이게 남긴다. 비용이 1원 미만이라 막는 쪽이 더 손해. (카카오 제한은 fail-closed인데, 그쪽은 일일 무료 한도가 있어서 다르다.)
- 캐시된 문장도 횟수를 깎는지 헷갈린다 → 사용자에게 보이는 규칙은 "하루 5번"이므로 **요청마다** 센다(캐시 여부 무관).
- 옛 앱(광고·제한 모름)이 6회째에 "Request failed with status code 429" 같은 영어 오류를 낸다(옛 앱은 `error.message`를 토스트하고, 앱이 버전 헤더를 안 보내서 서버가 옛 앱을 구별 못 함) → (1) 제한은 env `AI_DAILY_FREE`(0이면 끔)로 **꺼진 채 배포**하고, 광고 버전 앱이 출시되면 5로 켜면서 Remote Config 강제 업데이트를 건다. (2) 초과 응답은 429가 아니라 **200 + `songs: []` + `message`** 로 보낸다 — 옛 앱도 결과 화면에 `data.message`를 그대로 보여 준다.
- 새 앱인데 보상형 광고가 없다(새 AdMob 앱이라 국내 광고 채움이 적음, 또는 `ads_enabled` 꺼짐) → 사용자가 우리 사정 때문에 5회에 갇히지 않게, 광고를 못 불러오면 **광고 없이 `ai-bonus`를 부른다**(Claude 판단). 일일 상한(보너스 3번)은 그대로라 남용 한도는 같다.
- 테스트 중 실제 광고를 눌러 AdMob 계정이 정지된다 → 개발 빌드는 항상 Google 테스트 광고 ID(`TestIds`). 실제 광고 ID는 릴리스 빌드의 `react-native-config` env에만.
- iOS 심사 거절 → ATT(추적 허용) 팝업을 광고 초기화 **전에** 띄우고, `Info.plist`에 `NSUserTrackingUsageDescription`·`SKAdNetworkItems`, 앱 개인정보 라벨 갱신.
- Play 정책 위반 → Play Console "광고 포함" 표시, 데이터 보안 양식에 광고 ID 수집 추가.

## 접근 (고른 것과 버린 것)

| 안 | 내용 | 결과 |
|---|---|---|
| A. 하단 고정 배너 | 노출 최대. 떠 있는 탭바와 어색, 검색 중에도 차지 | 버림 |
| **B. 화면 안 배너 + 쉬는 타이밍 전면 + AI 초과분 보상형** | 덜 거슬림. 수익은 전면·보상형이 냄 | **고름 (사용자)** |
| C. B + 앱 열기·곡 상세 전면 | 수익 최대. 노래방 흐름을 끊음 | 버림 |

AI 추천: "매번 보상형"(1원 미만 아끼려 30초 뺏음) / "제한 없음"(남용 막을 장치 없음) / **"하루 N회 무료 + 초과분 보상형"** 중 마지막을 사용자가 고름, N=5.

## 설계

### 1. 백엔드: AI 하루 5회

`internal/handler/functionCallingWithTypesRecommendation.go` 요청 바인딩 뒤, Gemini·검색 전에 확인한다. 카운터는 `kakaoLimit.go`의 `kakaoCount`(INCR+EXPIRE 파이프라인)와 같은 방식, KST 날짜는 `konoKST` 재사용.

- 키: `airec:quota:{memberId}:{yyyymmdd}` (KST, TTL 48h) — 오늘 쓴 횟수.
- 키: `airec:bonus:{memberId}:{yyyymmdd}` — 오늘 광고로 받은 추가 횟수.
- 허용 조건: 쓴 횟수(이번 요청 포함) ≤ 5 + 보너스.
- 무료 횟수: env `AI_DAILY_FREE` (기본 0 = 제한 끔, 광고 앱 출시 때 5). 0이면 카운트도 안 한다.
- 초과: HTTP **200**, data `{ "songs": [], "message": "오늘 AI 추천 5번을 다 썼어요", "limited": true, "canWatchAd": bool }`. 초과 요청은 Gemini를 부르지 않는다. (429 대신 200인 이유: 옛 앱이 `message`를 보여 줌.)
- 실패한 요청(5xx)도 횟수에 들어간다(Claude 판단: 단순함. 장애가 길면 env로 끔).
- 성공 응답 data에 `remaining`(오늘 남은 횟수)을 더한다 — 앱이 "오늘 3번 남음"을 보여줄 수 있게. 기존 필드는 그대로(옛 앱 호환).
- 새 API `POST /api/v2/recommend/recommendation/ai-bonus` (AuthMiddleware): 보상형 광고 시청 후 앱이 부른다. 보너스 +3. **하루 최대 3번**(보너스 상한 9 → 하루 총 14회). 상한 넘으면 200 + `canWatchAd:false`(+ 오늘 보너스 다 씀 메시지).
- 비회원(게스트)도 회원과 똑같이 `memberId` 기준(사용자 결정). 게스트 로그인마다 새 회원이 생겨 다시 로그인하면 5회가 새로 생기는 구멍은 둔다 — 회당 1원 미만이라 막는 이득이 작다.
- Redis 오류: 허용 + `log` + `pkg.SendToSentryWithStack` (fail-open, 보이게).

**보상 지급(SSV 안 함):** 앱이 "광고 다 봤어요"라고 보내면 믿는다. 조작해도 얻는 건 하루 최대 9회(몇 원)이고 일일 상한이 남용을 막는다. 코드에 `shortcut: 보상은 클라이언트를 믿음, 보너스 남용이 보이면 AdMob SSV로` 주석.

테스트: 5회 허용·6회째 `limited`, env 0이면 무제한, 보너스 후 3회 더, 보너스 4번째 거절, 날짜 바뀌면 초기화, Redis 오류 시 허용. `kakaoLimit_test.go`의 방식을 따른다.

### 2. 앱: 광고 SDK

- `react-native-google-mobile-ads` 추가, AdMob 앱 ID(iOS·안드로이드 각각) 설정. 네이티브 다시 빌드(Pod 설치·Gradle).
- 시작 순서(`src/hooks/useInit.ts`): Remote Config 받기 → `ads_enabled`가 true면 → (iOS) `react-native-permissions`로 ATT 요청 → UMP 동의(`AdsConsent`, EEA 사용자에게만 폼이 뜸) → `mobileAds().initialize()`.
- 광고 단위 ID: 릴리스는 `react-native-config` env(배너·전면·보상형 × iOS·안드로이드 = 6개), `__DEV__`면 `TestIds`.
- Remote Config 새 키: `ads_enabled`(기본 true), `interstitial_min_interval_sec`(기본 180).
- 광고 코드는 `src/components/ads/` 한 곳: `InlineBanner`(적응형 배너, 실패 시 높이 0), `maybeShowInterstitial()`(간격 확인 후 준비된 것만 띄움, 다음 것 미리 로드), `showRewarded()`(보상 받으면 resolve).

### 3. 광고 자리

| 자리 | 종류 | 위치 |
|---|---|---|
| 홈 (`HomeScreen`) | 인라인 배너 1개 | 스크롤 섹션 사이 (첫 화면 아래쪽) |
| 곡 상세 (`SongScreen`) | 인라인 배너 1개 | 연관곡 `FlatList` 맨 끝(ListFooter) |
| 보관함 (`KeepScreen`) | 인라인 배너 1개 | 목록 맨 끝 |
| 놀이터 메인 (`PlaygroundScreen`) | 인라인 배너 1개 | 세 칸 아래 |
| 월드컵·퀴즈 결과, 룰렛·사다리 결과 | 전면 | 결과를 보고 **나갈 때** (3분 간격) |
| AI 추천 6회째부터 | 보상형 | `limited` 받으면 "광고 보고 3번 더" 시트 |
| 검색 탭·검색 결과·코노지도 | 없음 | 노래방에서 급히 쓰는 흐름 |

AI 화면(`useAiLlm.ts`): `limited:true`면 결과 화면 대신 시트("오늘 무료 5번을 다 썼어요 · 광고 보고 3번 더"). `canWatchAd:false`면 "내일 다시 써 주세요"만. 보상 받으면(광고를 못 불러왔으면 광고 없이) `ai-bonus` 호출 → 성공하면 방금 문장으로 바로 다시 검색. 성공 응답의 `remaining`으로 입력창 근처에 "오늘 N번 남음" 작게.

### 4. 사용자가 할 일 (Claude가 못 함: 계정·정책 동의)

1. AdMob 계정·앱 2개(iOS·안드로이드) 만들기, 광고 단위 6개 만들기 → ID를 Claude에게 전달.
2. `app-ads.txt`를 스토어에 등록된 개발자 웹사이트 도메인 루트에 올리기(Claude가 파일 내용·배포 위치 준비 가능).
3. App Store 개인정보 라벨, Play Console 광고 포함·데이터 보안 양식 갱신.
4. AdMob 결제 정보(수익 받을 계좌) 등록.

### 5. 순서

백엔드(제한 꺼진 채 + ai-bonus) 먼저 배포 → 앱(SDK·자리·보상형) 출시 → `AI_DAILY_FREE=5`로 켜고 Remote Config 강제 업데이트.

## 빌더에게 남긴 것

- 홈에서 배너를 넣을 정확한 섹션 사이(첫 화면을 가리지 않는 곳).
- "결과에서 나간다"의 정확한 의미(뒤로가기 / 다시하기).
- 룰렛·사다리는 결과 화면이 따로 없을 수 있음 → "결과가 나온 뒤 그 게임 화면을 떠날 때"로 같은 규칙 적용.

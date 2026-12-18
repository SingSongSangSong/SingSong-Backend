# 놀이터 2차 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 놀이터 이름·배치를 알기 쉽게 바꾸고, 내 노래방 카드(서버 API + 공유 화면)와 곡 상세 영상 전환을 더한다.

**Architecture:** 서버는 `GET /api/v1/me/card` 하나를 더한다. 기록 집계는 SQL 한 번, AI 별명은 기존 `airec.Gemini.GenerateJSON` + Redis 캐시, 실패하면 규칙 별명. 앱은 놀이터 문구·버튼 배치·곡 상세 영상을 고치고, 카드 화면을 더해 `react-native-view-shot` + `react-native-share`로 공유한다. 두 레포 모두 아직 머지 전인 PR 브랜치(`claude/playground-hub`)에 쌓는다.

**Tech Stack:** Go 1.x + gin + database/sql(PostgreSQL) + go-redis v9 / React Native + TypeScript + react-query + jest.

**Spec:** `docs/superpowers/specs/2026-12-18-playground-2-design.md` (백엔드 레포)

**Repos:**
- 서버: `/Users/sunwupark/Downloads/프로젝트/SingSong-Backend/.claude/worktrees/project-revival-deployment-9d2b22` (branch `claude/playground-hub`, PR SingSong-Backend#289)
- 앱: `/Users/sunwupark/Downloads/프로젝트/SingSong-Frontend/.claude/worktrees/playground-hub` (branch `claude/playground-hub`, PR SingSong-Frontend#71)

## Global Constraints

- 서버 테스트: `go test -p 1 ./...` (`TEST_DATABASE_URL`, `TEST_REDIS_ADDR` 필요). `TEST_REDIS_ADDR`는 이 작업용으로 띄운 전용 컨테이너만 쓴다. `singsong-redis`(56379)·`singsong-pg*`·`singsong-pgvector`는 절대 쓰지 않는다 — `NewTestRedis`가 FLUSH한다.
- 앱 검사: `npx tsc --noEmit && npx jest`.
- 응답은 기존 `pkg.BaseResponse` 모양(`{message, data}`). 빈 목록은 `[]`(null 아님).
- 1.7.x 앱 호환: 새 API·새 필드만 추가. DB 테이블·컬럼 추가 없음(마이그레이션 없음).
- AI에는 장르·가수·곡 제목만 보낸다. 회원 정보·가사·검색 문장은 보내지 않고 로그에도 남기지 않는다.
- 별명 12자 이내, 한 줄 40자 이내(rune 기준). 넘으면 규칙 별명.
- AI 호출 시간 제한 8초. Redis 캐시 `card:{memberId}:{hash}` 24h, 하루 표시 `card:{memberId}:day:{KST yyyy-mm-dd}` 24h, 마지막 별명 `card:{memberId}:last` 30일.
- AI 실패·Redis 실패는 `pkg.SendToSentryWithStack`으로 보낸다(조용히 묻지 않는다).
- 앱 색은 `designatedColor`만. 새 버튼에 `accessibilityLabel`. 레포가 공개라 비밀값 커밋 금지.
- 문구는 스펙 1.3 표 그대로.

## Review Focus

1. 기록이 전부 몰라요이거나 삭제된 곡뿐인 회원 → `ready:false`, 500 아님. (Task 1 테스트)
2. Gemini가 길이 넘친 별명·깨진 JSON·빈 값을 줌 → 규칙 별명. (Task 2 테스트)
3. Redis가 안 됨 → Gemini를 부르지 않고 규칙 별명으로 200. (Task 2 테스트)
4. 제목·가수에 `&`, `#`, `/`, 공백이 있는 곡 → 유튜브 검색 URL이 깨지지 않음. (Task 5 테스트)
5. 영상이 TJ만 있는 곡 / 둘 다 없는 곡 → TJ 바로 재생 / [유튜브에서 찾기]. (Task 5 테스트)

---

## 서버

### Task 1: 카드 집계 `cardStats`

**Files:**
- Create: `internal/handler/card.go`
- Test: `internal/handler/card_test.go`

**Interfaces:**
- Produces:
  ```go
  type CardGenre struct { Name string `json:"name"`; Ratio float64 `json:"ratio"` }
  type CardSong struct { SongID int64 `json:"songId"`; SongName string `json:"songName"`; SingerName string `json:"singerName"`; Album string `json:"album"` }
  type CardStats struct {
      Ready     bool        `json:"ready"`
      Genres    []CardGenre `json:"genres"`
      Artists   []string    `json:"artists"`
      TopSongs  []CardSong  `json:"topSongs"`
      SungCount int         `json:"sungCount"`
      KeptCount int         `json:"keptCount"`
  }
  func cardStats(ctx context.Context, db *sql.DB, memberID int64) (CardStats, error)
  ```

- [ ] **Step 1: 실패하는 테스트** (`pkg.NewTestPG`로 회원·곡·`member_action`·`keep_list`·`keep_song` 시드)
  - `TestCardStatsScoring`: SING 2번 한 곡 A(발라드, 가수 X), 보관함에만 있는 곡 B(댄스, 가수 Y), 보관함 두 리스트에 다 있는 곡 C(`"발라드, R&B"`, 가수 X) → `TopSongs[0].SongID == A`(점수 6), `Artists[0] == "X"`, B·C는 각 1점(C는 한 번만), `SungCount == 1`, `KeptCount == 2`, `Ready == true`.
  - `TestCardStatsGenreRatios`: 위 데이터 → 발라드 = 6+1=7, R&B 1, 댄스 1 → `[{발라드 0.78} {R&B 0.11} {댄스 0.11}]` 처럼 합이 정확히 1.00(소수 둘째 자리, 나머지 큰 순 보정). 같은 점수는 이름 오름차순.
  - `TestCardStatsExcludesUnknownAndDeleted`: 기록이 몰라요 곡·삭제된 곡뿐 → `Ready == false`, `Genres`/`Artists`/`TopSongs`는 길이 0이고 `nil` 아님, 카운트 0. (Review Focus 1)
  - `TestCardStatsFewSongs`: 곡 2개 → `Ready == false`.
  - `TestCardStatsEmptyGenresHidden`: 곡 3개 모두 genre 비어 있음 → `Ready == true`, `Genres` 길이 0.
- [ ] **Step 2:** `TEST_DATABASE_URL=… TEST_REDIS_ADDR=… go test -p 1 ./internal/handler -run TestCardStats` → FAIL (`undefined: cardStats`)
- [ ] **Step 3: 구현** — 곡 점수 = 살아 있는 SING 행 수×3 + (내 살아 있는 keep_list의 살아 있는 keep_song에 있으면 1). `song_info.deleted_at is null`, 살아 있는 UNKNOWN 곡 제외(`unknownSongIDs` 재사용 가능). 장르는 쉼표로 나눠 trim, 장르마다 곡 점수를 더함. 18번 후보 동점은 SING/KEEP 최근 시각 내림차순. 최대 3개씩. 곡 3개 미만이면 `Ready=false`와 빈 슬라이스.
- [ ] **Step 4:** 같은 명령 → PASS
- [ ] **Step 5:** `git commit -m "feat(card): my karaoke card stats from sung and kept songs"`

### Task 2: AI 별명 + `GET /api/v1/me/card`

**Files:**
- Modify: `internal/handler/card.go`
- Modify: `router/router.go` (route), `router/router_smoke_test.go` (표에 한 줄)
- Test: `internal/handler/card_test.go`

**Interfaces:**
- Consumes: Task 1 `cardStats`, `CardStats`.
- Produces:
  ```go
  type MyCardResponse struct { CardStats; Nickname string `json:"nickname"`; OneLine string `json:"oneLine"` }
  func ruleNickname(s CardStats) (nickname, oneLine string)
  func MyCard(db *sql.DB, rdb *redis.Client, gem *airec.Gemini, now func() time.Time) gin.HandlerFunc
  ```
  라우트: `r.GET("/api/v1/me/card", middleware.AuthMiddleware(db), handler.MyCard(db, rdb, aiDeps.Gemini, time.Now))`

- [ ] **Step 1: 실패하는 테스트** (가짜 Gemini는 `internal/airec/gemini_test.go`처럼 `httptest.NewServer` + `&airec.Gemini{Key:"k", BaseURL: srv.URL, Model:"m", HTTP: srv.Client()}`)
  - `TestMyCardGuest401`: memberId 0 → 401.
  - `TestMyCardNotReady`: 곡 2개 → 200, `ready:false`, `nickname:""`, Gemini 호출 0번.
  - `TestMyCardUsesGemini`: Gemini가 `{"nickname":"새벽 감성 발라더","oneLine":"조용히 시작해서 3절에 터지는 타입"}` → 응답에 그대로. Gemini 요청 본문에 회원 id·이메일 문자열이 없다.
  - `TestMyCardCacheHit`: 같은 요청 두 번 → Gemini 호출 1번.
  - `TestMyCardDailyLimit`: 첫 호출 뒤 기록을 바꿔(해시 달라짐) 같은 KST 날짜에 다시 → Gemini 호출 그대로 1번, 응답 별명은 `card:{id}:last` 값.
  - `TestMyCardGeminiBadOutput` (표 테스트): 13자 별명 / 41자 한 줄 / 깨진 JSON / 빈 문자열 / 500 / 9초 지연 → 모두 200 + `ruleNickname` 값. (Review Focus 2)
  - `TestMyCardNilGemini`: `gem == nil` → 규칙 별명.
  - `TestMyCardRedisDown`: 닫힌 Redis 클라이언트(`rdb.Close()` 후 전달) → 200 + 규칙 별명, Gemini 호출 0번. (Review Focus 3)
  - `TestRuleNickname`: 첫 장르 "발라드" → `"감성 발라더"`, "댄스" → `"분위기 메이커"`, 표에 없는 장르 → `"노래방 만능캐"`, 한 줄은 `"{Artists[0]}를 자주 부르는 사람"`(가수 없으면 `"뭐든 잘 부르는 사람"`).
  - 라우터: `router_smoke_test.go` 표에 `GET /api/v1/me/card` 한 줄(토큰 없으면 401).
- [ ] **Step 2:** `go test -p 1 ./internal/handler -run 'TestMyCard|TestRuleNickname' && go test -p 1 ./router` → FAIL
- [ ] **Step 3: 구현**
  - 시스템 지시문(코드 상수): 한국어, 장난스럽고 칭찬하는 말투, 비꼬기·외모·실력 깎아내리기 금지, 별명 12자·한 줄 40자 이내.
  - 사용자 입력: 장르 이름·비율, 가수, 곡 제목만.
  - 스키마: `{"type":"object","properties":{"nickname":{"type":"string"},"oneLine":{"type":"string"}},"required":["nickname","oneLine"]}`.
  - 해시 = 장르·가수·곡 id를 이어 붙인 문자열의 sha1 앞 12자.
  - 순서: 캐시 키 있으면 그 값 → 하루 표시 있으면 `last` 값(없으면 규칙) → Gemini(`context.WithTimeout` 8s) → 검증 통과하면 캐시·하루 표시·last 저장 → 실패하면 규칙 별명 + Sentry. Redis 오류가 하나라도 나면 Gemini를 부르지 않고 규칙 별명 + Sentry.
  - 규칙 별명 표(첫 장르 → 별명): 발라드 → 감성 발라더, 댄스 → 분위기 메이커, 랩/힙합 → 랩 좀 하는 사람, R&B → 그루브 장인, 록/메탈 → 샤우팅 담당, 인디 → 숨은 명곡 수집가, 트로트 → 흥 부자, J-POP → 제이팝 덕후, POP → 팝송 장인, 그 밖 → 노래방 만능캐.
- [ ] **Step 4:** 같은 명령 → PASS. 그다음 `go vet ./... && go test -p 1 ./...` → 모두 ok.
- [ ] **Step 5:** `git commit -m "feat(card): AI nickname with cache and rule fallback, GET /api/v1/me/card"`

---

## 앱

### Task 3: 이름·문구 바꾸기, 코노 지도 빼기

**Files:**
- Modify: `src/constants/navigations.ts:13` (`PLAYGROUND: '놀이터'`)
- Modify: `src/components/module/PlaygroundGameCards.tsx` (배너·아이콘·오늘 해볼 것 문구, 지도 제거)
- Modify: `src/navigations/stack/PlaygroundStackNavigator.tsx` 또는 `src/screens/playground/SongPickScreen.tsx` (노래 뽑기 화면 제목 → `뭐 부를지 모를 때`)
- Delete: `src/utils/map.ts`, `__tests__/map.test.ts`
- Test: `__tests__/playgroundScreen.test.tsx`, `__tests__/game.test.tsx`(배너 문구를 검사하는 기존 테스트), `__tests__/songPickScreen.test.tsx`

**Interfaces:**
- Produces: 아이콘 줄 4번째 자리 `IconTile label="내 카드"`와 오늘 해볼 것 마지막 줄 `title="내 노래방 카드"`는 이 Task에서 자리만 만들고 `onPress`는 `navigation.navigate(playgroundStackNavigations.PLAYGROUND_MY_CARD)` — 상수와 화면은 Task 6이 만든다. 이 Task에서는 상수 `PLAYGROUND_MY_CARD: '_PlaygroundMyCard'`와 `types/navigation.ts`의 `[PLAYGROUND_MY_CARD]: undefined`까지 넣고, 스택 화면 등록은 Task 6.

- [ ] **Step 1: 실패하는 테스트 (문구는 스펙 1.3 그대로)**
  - 허브: `getByText('노래 퀴즈')`, `getByText('최애 월드컵')`, `getByText('랜덤 노래')`, `getByText('내 카드')`; `queryByText('코노 지도')`·`queryByText('근처 코인노래방')`는 null.
  - 오늘 해볼 것: `'노래 맞히기 퀴즈'` + `'앨범 표지·발매연도 보고 맞히기'`; 테마 "가수 월드컵"이면 `'최애 가수 월드컵'` + `'둘 중 더 좋은 쪽을 골라 1등 찾기'`; `'나온 곡은 무조건 부르기'` + `'뭐 부를지 모를 때'`; `'내 노래방 카드'` + `'내 노래방 카드 만들고 자랑하기'`.
  - 배너: 테마 "가수 월드컵" → `'이번 주 최애 가수 월드컵'`.
  - 퀴즈 끝난 날은 기존 `오늘 완료 {n}/5`를 그대로 둔다(제목만 대체).
  - 노래 뽑기 화면 제목 `'뭐 부를지 모를 때'`.
  - 탭 라벨: `mainTabNavigations.PLAYGROUND === '놀이터'`.
- [ ] **Step 2:** `npx jest __tests__/playgroundScreen.test.tsx __tests__/game.test.tsx __tests__/songPickScreen.test.tsx` → FAIL
- [ ] **Step 3: 구현** — 문구 교체, `openMapChooser` import·아이콘·줄 삭제, `map.ts`·`map.test.ts` 삭제. 접근성 라벨도 새 이름으로.
- [ ] **Step 4:** 같은 명령 → PASS, `npx tsc --noEmit` → 0
- [ ] **Step 5:** `git commit -m "feat(playground): clear names, drop coin karaoke map"`

### Task 4: 불렀어요 | 몰라요 한 줄

**Files:**
- Modify: `src/components/card/SingNowCard.tsx`, `src/components/module/songDetail/SongInfo2.tsx` (≈ 290-315), `src/screens/playground/SongPickScreen.tsx` (≈ 290-305)
- Test: `__tests__/singNow.test.tsx`, `__tests__/songPickScreen.test.tsx`, 곡 상세는 기존 테스트가 있으면 거기, 없으면 `__tests__/songInfoButtons.test.tsx`

- [ ] **Step 1: 실패하는 테스트** — 세 곳 모두 `testID="sing-unknown-row"`인 View가 있고, 그 `props.style`을 펼치면 `flexDirection: 'row'`이며, 그 안의 자식 순서가 불렀어요 버튼 → 몰라요 버튼(`within(row).getAllByRole('button')`의 a11y 라벨 순서). 노래 뽑기 화면은 `다시 뽑기`가 이 줄 밖(위)에 있다.
- [ ] **Step 2:** 해당 jest 파일 → FAIL
- [ ] **Step 3: 구현** — 두 버튼을 `flexDirection:'row'` View에 넣고 각 `flex:1`, 사이 간격 8. 기존 hitSlop·라벨·동작은 그대로. `onUnknown`이 없는 `SingNowCard`는 불렀어요만 한 줄 가득.
- [ ] **Step 4:** 같은 명령 → PASS, `npx tsc --noEmit` → 0
- [ ] **Step 5:** `git commit -m "feat(ui): sing and unknown buttons side by side"`

### Task 5: 곡 상세 영상 전환·유튜브 찾기

**Files:**
- Create: `src/utils/video.ts`
- Modify: `src/components/module/songDetail/SongInfo2.tsx` (플레이어 ≈ 60-100, 190-200)
- Test: `__tests__/video.test.ts`, 곡 상세 테스트(Task 4와 같은 파일)

**Interfaces:**
- Produces:
  ```ts
  export type VideoKind = 'lyrics' | 'tj';
  export function videoPlan(lyricsId?: string, tjId?: string): {initial: VideoKind | null; canSwitch: boolean};
  export function youtubeSearchUrl(title: string, artist: string): string;
  ```
- [ ] **Step 1: 실패하는 테스트**
  - `videoPlan('a','b')` → `{initial:'lyrics', canSwitch:true}`; `videoPlan('', 'b')` → `{initial:'tj', canSwitch:false}`; `videoPlan('a','')` → `{initial:'lyrics', canSwitch:false}`; `videoPlan('', '')`·`videoPlan(undefined, undefined)` → `{initial:null, canSwitch:false}`. (Review Focus 5)
  - `youtubeSearchUrl('사랑 & 전쟁 #1', 'A/B')` → `'https://www.youtube.com/results?search_query=' + encodeURIComponent('사랑 & 전쟁 #1 A/B')`. (Review Focus 4)
  - 곡 상세: 둘 다 있으면 `[노래방 영상]` 버튼이 보이고 누르면 플레이어 `videoId`가 tjId로, 버튼 글씨가 `[가사 영상]`으로 바뀜; 둘 다 없으면 `유튜브에서 찾기` 버튼, 누르면 `Linking.openURL(youtubeSearchUrl(제목, 가수))`; `openURL`이 거부되면 `Alert.alert('유튜브를 열 수 없어요')`.
- [ ] **Step 2:** `npx jest __tests__/video.test.ts <곡 상세 테스트>` → FAIL
- [ ] **Step 3: 구현** — 곡 정보 응답의 `lyricsVideoId`/`tjVideoId`로 `videoPlan`. 지금 주석 처리된 tj 분기(≈ 93-98)는 이걸로 대체하고 지운다. 화면 이동 값은 늘리지 않는다.
- [ ] **Step 4:** 같은 명령 → PASS, `npx tsc --noEmit` → 0
- [ ] **Step 5:** `git commit -m "feat(song): switch karaoke/lyrics video, find on YouTube"`

### Task 6: 내 노래방 카드 화면 + 공유

**Files:**
- Modify: `package.json`, `package-lock.json`, `ios/Podfile.lock` (`npm install react-native-view-shot react-native-share`, `cd ios && LANG=en_US.UTF-8 LC_ALL=en_US.UTF-8 pod install`)
- 두 네이티브 모듈은 테스트 파일 안에서 `jest.mock('react-native-view-shot')`, `jest.mock('react-native-share')`로 막는다(jest setup 파일 없음)
- Create: `src/types/card.ts`, `src/api/card-api.ts`, `src/screens/playground/MyCardScreen.tsx`
- Modify: `src/constants/api.ts`(`API_EXPLORE`에 `ME_CARD: 'v1/me/card'`), `src/navigations/stack/PlaygroundStackNavigator.tsx`(화면 등록, 제목 `내 노래방 카드`)
- Test: `__tests__/myCardScreen.test.tsx`

**Interfaces:**
- Consumes: Task 2 응답 모양(`MyCardResponse`), Task 3 상수 `PLAYGROUND_MY_CARD`, 기존 `useGuestLogin()`의 `isGuest`/`goLogin`.
- Produces:
  ```ts
  export type MyCard = {ready: boolean; nickname: string; oneLine: string; genres: {name: string; ratio: number}[]; artists: string[]; topSongs: {songId: number; songName: string; singerName: string; album: string}[]; sungCount: number; keptCount: number};
  export async function getMyCard(): Promise<MyCard>;
  ```
  react-query 키 `['myCard']`.

- [ ] **Step 1: 실패하는 테스트** (`getMyCard`, `captureRef`, `Share.open` mock)
  - 게스트(`isGuest === true`) → `'로그인하면 내 노래방 카드를 만들 수 있어요'` + 로그인 버튼, `getMyCard` 호출 0번.
  - `ready:false` → `"보관함에 곡을 담거나 노래방에서 '불렀어요'를 누르면 카드가 만들어져요"` + `탐색하러 가기` 버튼(누르면 탐색 탭으로 이동), 공유 버튼 없음.
  - `ready:true` → 별명, 한 줄, `'발라드 45%'`, 가수 3명, 곡 1·2·3, `'불렀어요 12곡 · 보관함 48곡'`, `'싱송생송'` 글자, 이메일·회원 이름 없음.
  - `genres: []` → `'많이 고른 장르'` 줄이 없다.
  - 오류 → `'카드를 불러오지 못했어요'` + `다시 시도`.
  - `이미지로 공유하기` 누르면 `captureRef` → `Share.open({url})`; 사용자가 취소(`Share.open`이 `{message:'User did not share'}` 등 취소 오류로 reject)하면 알림 없음, 그 밖의 오류는 `Alert.alert('공유하지 못했어요')`.
- [ ] **Step 2:** `npx jest __tests__/myCardScreen.test.tsx` → FAIL
- [ ] **Step 3: 구현** — 카드 영역 `ref`에 `captureRef(ref, {format:'png', quality:1})`. 세로형 카드, 색은 `designatedColor`. 허브의 "내 카드" 아이콘과 "내 노래방 카드" 줄이 이 화면으로 간다.
- [ ] **Step 4:** 같은 명령 → PASS, 전체 `npx tsc --noEmit && npx jest` → 모두 통과
- [ ] **Step 5:** `git commit -m "feat(playground): my karaoke card screen with image share"` (pbxproj가 pod install로 바뀌면 그 변경이 의존성 추가 때문인지 확인하고, 새 라이브러리 때문이면 같이 커밋; 무관한 로케일·경로 변경이면 되돌린다)

---

## 끝나고

- 전체 브랜치 리뷰(서버 `5ab8add..HEAD`, 앱 `c0a5c2c..HEAD`).
- iOS 시뮬레이터 Release 빌드로 놀이터·노래 뽑기·곡 상세·카드 화면 확인(로컬 서버, `.env` HOST는 `http://localhost:<port>/api`). 확인 뒤 임시 파일(.env, GoogleService-Info.plist, ios/build) 정리.
- PR SingSong-Backend#289, SingSong-Frontend#71 설명에 2차 내용 추가. 머지·배포·1.8.0은 사용자가 "머지해"라고 한 뒤.

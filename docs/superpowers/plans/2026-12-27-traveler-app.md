# 여행객용 앱 화면 (3/3) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 외국어로 처음 연 사람이 노래 종류를 고르면 아는 노래가 바로 보이고, 코노에서 번호를 크게 본다.

**Architecture:** 고른 종류는 폰에 저장하고 훅 하나(`useStarterSongs`)가 대표곡을 받아 첫 화면, 홈, 검색 화면이 함께 쓴다. 번호 크게 보기는 앱에 하나만 띄우는 시트이고 어디서든 부른다. 모두 `getLang() !== 'ko'`일 때만 나온다.

**Tech Stack:** React Native, zustand, @tanstack/react-query, twrnc, jest(SingSong-Frontend)

**Spec:** `docs/superpowers/specs/2026-12-27-traveler-songs-design.md` 2·3·4·7절. 앞 계획: `2026-12-27-starter-songs.md`(2/3).

## Global Constraints

- 작업 폴더: `SingSong-Frontend/.claude/worktrees/traveler`(브랜치 `claude/traveler`, `origin/main`에서). **앱 PR #136(`claude/continue-home`)이 합쳐진 뒤에 시작한다.**
- 한국어 화면은 첫 화면, 홈, 검색, 번호 누르기 모두 그대로다.
- 종류 이름은 어느 언어에서나 `K-pop`, `中文歌`, `日本の曲`, `Pop`. 번역하지 않는다.
- 미리 고르는 종류: `ja` → jpop, kpop / `zh`, `zh-TW` → cpop, kpop / 나머지 → kpop, pop.
- 새 글은 한국어로 `t('…')`에 쓰고 7개 언어 표(`src/i18n/{en,vi,th,id,ja,zh,zhTW}.ts`)를 모두 채운다.
- 새 라이브러리를 넣지 않는다. 스토어 빌드와 제출은 하지 않는다.
- 옛 서버(주소가 없어 404)에서도 첫 화면은 인기차트로 넘어가고 홈 줄은 숨는다.

## Review Focus

- 대표곡이 오기 전에 첫 화면이 인기차트를 잠깐 보였다가 바뀜: 누르려던 줄이 바뀌지 않게 기다리는 표시를 보인다 → Task 2
- 종류를 바꾼 직후 옛 종류의 곡이 섞임 → Task 1
- 폰에 저장된 종류가 깨졌거나 모르는 값: 언어에 맞춰 미리 정한 종류로 보인다 → Task 1
- 언어를 바꿈: 고른 적이 없으면 새 언어의 종류로, 고른 적이 있으면 그대로 → Task 1
- 번호를 누를 때 곡 화면까지 함께 열림 → Task 3

---

### Task 1: 고른 종류와 대표곡

**Files:** Create `src/constants/songKinds.ts`, `src/store/useSongKindsStore.ts`, `src/hooks/useStarterSongs.ts`, `__tests__/songKinds.test.tsx`. Modify `src/constants/api.ts`, `src/api/song-api.ts`, `src/constants/index.ts`, `App.tsx:117`(언어 저장소 `init` 옆), `__tests__/api-paths.test.ts`

**Interfaces:**
- Produces: `type SongKind = 'kpop' | 'jpop' | 'cpop' | 'pop'`, `SONG_KINDS: {key: SongKind; label: string}[]`(순서 kpop, cpop, jpop, pop), `defaultKinds(lang: Lang): SongKind[]`
- Produces: `useSongKindsStore`: `{chosen: SongKind[] | null; init(): Promise<void>; setKinds(kinds: SongKind[]): Promise<void>}`. AsyncStorage 키 `SONG_KINDS`. `useSongKinds(): SongKind[]` = `chosen ?? defaultKinds(lang)`
- Produces: `getStarterSongs(kinds: SongKind[]): Promise<StarterSong[]>`(`v1/songs/starter?kinds=cpop,kpop`, `artistName`을 `singerName`으로), `useStarterSongs(enabled: boolean): {songs: StarterSong[]; loading: boolean}`. 쿼리 키 `['starterSongs', ...kinds]`, `retry: false`, `staleTime` 1시간. 한국어이면 부르지 않고 빈 목록.

- [ ] **Step 1: 실패하는 테스트:** 언어 7개의 `defaultKinds`; 저장하고 다시 읽음; 저장된 값이 `"{"`, `["trot"]`, `[]`이면 `chosen`은 `null`; 언어를 `ja`→`zh`로 바꾸면 고른 적 없을 때만 바뀜; 종류를 바꾸면 새 종류의 곡만 나옴; 주소와 `kinds` 모양; 한국어이면 요청 0번; 404이면 `songs: []`, `loading: false`.
- [ ] **Step 2:** `npx jest songKinds api-paths` → FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4:** 같은 명령 → PASS
- [ ] **Step 5: Commit** `feat(starter): 고른 노래 종류의 대표곡을 받는다`

### Task 2: 첫 화면

**Files:** Create `src/components/module/KindChips.tsx`. Modify `src/screens/auth/OnboardingScreen.tsx`, `src/hooks/useFirstSongs.ts`. Test: `__tests__/onboardingScreen.test.tsx`

**Interfaces:**
- Consumes: Task 1
- Produces: `KindChips({selected, onChange}: {selected: SongKind[]; onChange: (kinds: SongKind[]) => void})` — 여러 개를 고르고, 고른 순서를 지킨다. 지금 화면의 `Chip` 모양을 쓴다.

- [ ] **Step 1: 실패하는 테스트** (언어 `en`, `zh-TW`)
  - 1단계 제목은 `무슨 노래를 부르고 싶어요?`, 아래 글은 `여러 개 골라도 돼요`의 번역. 남자/여자 노래와 분위기 칩이 없다. `zh-TW`는 `中文歌`와 `K-pop`이 골라져 있다.
  - 모두 끄면 "다음"이 눌리지 않는다. "다음" → `putMemberPreference({vocalRange: null, preferEasy: null})`(tags 없음), 고른 종류 저장, `onboarding_step`에 `kinds`가 실린다.
  - "건너뛰기" → 미리 고른 종류가 저장되고 같은 `putMemberPreference`가 불린다.
  - 2단계는 대표곡 6곡, "다른 곡 보기"는 다음 6곡. 이미 담은 곡은 빠진다. 오는 동안은 도는 표시이고 인기차트를 부르지 않는다. 대표곡이 비거나 실패하면 인기차트.
  - 3단계 "코노예요": 담은 곡이 있으면 보관함, 없으면 `replace(MAIN, {screen: SEARCH, params: {screen: SEARCH_FOCUSED, initial: false, params: {keyword: ''}}})`.
  - 홈 카드에서 열면(`from: 'home'`) 외국어는 대표곡, 한국어는 지금처럼.
  - 언어 `ko`의 기존 테스트는 고치지 않고 모두 통과한다.
- [ ] **Step 2:** `npx jest onboardingScreen` → 새 테스트만 FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4:** `npx jest onboardingScreen firstSongsCard i18n` → PASS
- [ ] **Step 5: Commit** `feat(onboarding): 외국어로 열면 부르고 싶은 노래 종류부터 고른다`

### Task 3: 번호 크게 보기

**Files:** Create `src/components/message/BigNumberSheet.tsx`, `src/store/useBigNumberStore.ts`, `__tests__/bigNumber.test.tsx`. Modify `App.tsx`(시트 하나), `src/components/item/SongRow.tsx:154-160`, `src/components/item/{SearchSongItem,KeepSongV2Item}.tsx`, `src/components/module/songDetail/SongInfo2.tsx:224-232`

**Interfaces:**
- Produces: `openBigNumber(song: {songId: number; songNumber: number; songName: string; singerName: string}, from: 'search' | 'keep' | 'starter' | 'song'): void` — 한국어이면 아무 일도 안 한다. 이벤트 `big_number_open`에 `{from}`.
- Produces: `SongRow`의 새 칸 `numberFrom?: 'search' | 'keep' | 'starter'`. 주면 외국어에서 번호 알약이 단추가 된다. 곡을 고르는 목록(글쓰기, 보관함에 더하기, 편집)에는 주지 않는다.

- [ ] **Step 1: 실패하는 테스트**
  - 영어에서 검색 결과의 번호를 누르면 시트에 `봄날`, `Spring Day · BTS`, 번호, 누르는 법이 보이고 줄의 `onPress`는 불리지 않는다. 닫기와 뒤로가기로 닫힌다.
  - 영어 제목이 없는 곡은 원래 제목과 가수만 한 번씩 보인다.
  - 한국어이면 번호를 눌러도 시트가 없고 줄의 `onPress`가 불린다. `numberFrom`을 안 준 줄은 외국어에서도 지금 그대로다.
- [ ] **Step 2:** `npx jest bigNumber SongRow` → FAIL
- [ ] **Step 3: 구현.** 누르는 법 글은 한국어 열쇠 `리모컨에 이 번호를 누르고 시작을 누르세요`로 두고, 번역은 서버 `internal/handler/web/sing_text.json`의 `press` 문구 7개를 그대로 옮긴다. 번호는 한 줄에 다 보이게 `adjustsFontSizeToFit`.
- [ ] **Step 4:** `npx jest bigNumber SongRow songInfoButtons keepLists` → PASS
- [ ] **Step 5: Commit** `feat(number): 외국어 화면에서 번호를 누르면 크게 보인다`

### Task 4: 홈의 "아는 노래 찾기"

**Files:** Create `src/components/module/StarterModule.tsx`, `src/components/message/KindSheet.tsx`, `__tests__/starterModule.test.tsx`. Modify `src/screens/home/HomeScreen.tsx`("코노가 처음이세요?" 줄과 `SingNowModule` 사이), `src/components/module/SingNowModule.tsx`(`showTaste`), `src/components/index.ts`. Test: `__tests__/homeOrder.test.tsx`, `__tests__/singNow.test.tsx`

**Interfaces:**
- Consumes: Task 1, `KindChips`, `openBigNumber`
- Produces: `StarterModule({onPressSongButton, refreshing})` — `SingNowModule`과 같은 인자. `StarterSongs({from, onPressSong}: {from: 'search' | 'empty'; onPressSong: (song: StarterSong) => void})`는 Task 5가 쓰는 세로 목록(`SongRow`, 20곡).

- [ ] **Step 1: 실패하는 테스트**
  - 순서: `how-to` → `StarterModule` → `SingNowModule`. 한국어 홈에는 없다.
  - 가로 카드 20곡. 카드를 누르면 곡 화면, 번호를 누르면 시트. `종류 바꾸기` → 종류 시트에서 하나도 안 고르면 저장이 안 눌리고, 저장하면 새 종류의 곡이 온다.
  - 곡이 없거나 실패하면 줄이 없다. 오는 동안은 `SingNowModule`과 같은 빈 카드.
  - `SingNowModule`: 외국어이고 `needsTaste`이면 "취향 고르기" 카드가 없고, 담은 곡도 없으면 줄이 없다. 한국어는 지금 그대로.
- [ ] **Step 2:** `npx jest starterModule homeOrder singNow` → 새 테스트만 FAIL
- [ ] **Step 3: 구현.** 카드는 `SingNowCard`를 쓰고, 번호 누르기를 위한 칸 `onPressNumber?`를 더한다. 이벤트는 `starter_song_click`에 `{from: 'home', kind}`, `song_kinds_change`에 `{kinds}`.
- [ ] **Step 4:** 같은 명령 → PASS
- [ ] **Step 5: Commit** `feat(home): 외국어 홈에 고른 종류의 대표곡을 보인다`

### Task 5: 검색 화면과 번역 고침

**Files:** Modify `src/screens/search/SearchFocusScreen.tsx`, `src/components/module/search/SearchRecent.tsx`, `src/i18n/zh.ts:59`, `src/i18n/zhTW.ts:59`, 언어 표 7개. Test: Create `__tests__/searchStarter.test.tsx`

**Interfaces:**
- Consumes: `StarterSongs`, `openBigNumber`

- [ ] **Step 1: 실패하는 테스트**
  - 외국어, 글자 없음: 최근 검색이 있으면 그 아래에, 없으면 `최근 검색이 없습니다` 대신 대표곡. 최근 검색이 20개여도 대표곡까지 한 번에 내려간다.
  - 외국어, 0곡: `다른 글자로 찾아보세요. 가수 이름을 영어나 원래 글자로 쳐도 돼요`의 번역과 대표곡. 이벤트 `search_empty`(검색어는 싣지 않는다).
  - 대표곡 줄을 누르면 `SEARCH_SONG_DETAIL`.
  - 한국어는 두 화면 모두 지금 그대로이고 `search_empty`도 보내지 않는다.
  - `없음`의 번역은 `zh` `无`, `zh-TW` `無`.
- [ ] **Step 2:** `npx jest searchStarter i18n` → 새 테스트만 FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4:** `npx jest && npx tsc --noEmit && npm run lint` → 모두 PASS(이미 있던 lint 경고는 늘지 않음)
- [ ] **Step 5: Commit** `feat(search): 외국어 검색 화면에서 아는 노래를 바로 고른다`

### Task 6: 눈으로 확인하고 PR

- [ ] **Step 1:** 아이폰 시뮬레이터 하나로 `en`, `vi`, `th`, `id`, `zh`, `zh-TW`, `ja`의 첫 화면 세 단계, 홈, 빈 검색, 0곡 검색, 번호 크게 보기를 연다. 가장 좁은 폰(320pt)에서 잘리는 글이 없는지 본다. 시뮬레이터는 동시에 4개까지, 끝나면 내가 켠 것을 끈다.
- [ ] **Step 2:** `ko`의 첫 화면과 홈을 `origin/main`과 나란히 찍어 같은지 본다.
- [ ] **Step 3:** 대표곡 주소가 404인 서버(운영 배포 전이거나 로컬 옛 서버)로 첫 화면과 홈을 연다.
- [ ] **Step 4:** 푸시하고 PR을 만든다. 화면 사진을 붙인다. 머지는 사용자가 말할 때, 출시는 다음 묶음 버전에.

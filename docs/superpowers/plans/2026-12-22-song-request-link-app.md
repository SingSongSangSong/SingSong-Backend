# 신청곡 링크 (앱) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 놀이터에서 내 신청곡 링크를 만들어 공유하고, 받은 신청곡을 보고 처리한다.

**Architecture:** 놀이터 맨 위 카드 → 신청곡 화면 하나. 카드와 화면이 react-query 키 `['songRequests']`를 함께 쓴다. 불렀어요·담기·이미지 공유는 지금 있는 함수를 그대로 쓴다.

**Tech Stack:** React Native 0.88, react-query, twrnc, react-native-svg, view-shot, share. 새 의존성은 `qrcode-generator` 2.0.4 하나(MIT, 하위 의존성 없음, 네이티브 코드 없음).

**Spec:** `SingSong-Backend/docs/superpowers/specs/2026-12-22-song-request-link-design.md`

**작업 위치:** `SingSong-Frontend/.claude/worktrees/song-request-link`, 브랜치 `claude/song-request-link`, `origin/main`에서 딴다. 서버 계획(`…-server.md`)의 S1~S3 응답 모양을 쓴다.

## Global Constraints

- 링크는 로그인한 사람만 만든다. 게스트에게도 카드는 보이고, `링크 만들기`를 누르면 `goLogin()`.
- 이름은 1~8자. 회원 별명이 있고 `Anonymous`가 아니면 앞 8자를 미리 채운다.
- 옛 서버(404)면 카드를 숨긴다. 다른 오류면 카드를 남기고 누르면 화면에서 다시 시도한다.
- 공유 글: `나 노래방에서 뭐 부를까? 신청곡 받아요 🎤\n{링크}`.
- 색은 `designatedColor`, 글자는 `CustomText`, 버튼은 `PartyButton`. 라이트·다크 모두 읽혀야 한다. QR은 두 모드 모두 흰 바탕에 검은 칸.
- Modal 위에 Modal을 띄우지 않는다(iOS에서 안 뜬다). `담기`는 신청곡 화면의 시트가 닫힌 상태에서 부른다.
- 검증: `npx jest`, `npx tsc --noEmit`, `npx eslint <바꾼 파일>`.
- 시뮬레이터·에뮬레이터는 합쳐 4개까지, 내가 띄운 것은 끝나면 끈다.

## Review Focus

1. 불렀어요를 빠르게 두 번 누르면 요청은 한 번만 나가야 한다 → A3 테스트.
2. 불렀어요에서 `sing`은 되고 빼기가 실패하면 곡이 목록에 남고 다시 누를 수 있어야 한다 → A3 테스트.
3. 새 신청이 오는 중에 화면으로 돌아오면 목록과 카드 숫자가 새로 읽혀야 한다 → A2·A3 테스트.
4. 링크를 닫은 상태에서 공유하면 친구가 막힌 화면을 보므로, 닫힘 표시가 있고 공유 버튼이 막혀 있어야 한다 → A3 테스트.
5. 앱이 꺼진 상태에서 푸시를 누르면 신청곡 화면이 열리고 뒤로 가면 놀이터가 나와야 한다 → A5 기기 확인.

## 파일

| 파일 | 맡는 일 |
|---|---|
| `src/types/songRequest.ts`, `src/api/songRequest-api.ts` | 응답 모양과 API 일곱 개 |
| `src/utils/songRequest.ts` | 신청한 사람 글, 신청 수, 공유 글 |
| `src/components/module/SongRequestCard.tsx` | 놀이터 카드 |
| `src/components/module/QrCode.tsx` | QR 그림 |
| `src/screens/playground/SongRequestScreen.tsx` | 링크 만들기와 목록 |
| `src/components/message/SongRequestSheet.tsx` | ⋯·QR·설정·뽑기를 담는 시트 하나 |

---

### Task A1: API와 글 만들기

**Files:** Create `src/types/songRequest.ts`(`types/index.ts`에서 export), `src/api/songRequest-api.ts`, `src/utils/songRequest.ts`; Modify `src/constants/api.ts`; Test `__tests__/songRequest.test.ts`

**Interfaces — Produces:**

```ts
type SongRequestLink = {url: string; displayName: string; isOpen: boolean};
type SongRequestItem = {requestId: number; nickname: string; createdAt: string};
type RequestedSong = {songId: number; songNumber: number; songName: string; singerName: string; album: string; requests: SongRequestItem[]};
type SongRequests = {link: SongRequestLink | null; songs: RequestedSong[]};

getSongRequests(): Promise<SongRequests>                    // GET v1/song-requests
putSongRequestLink(body: {displayName?: string; isOpen?: boolean}): Promise<SongRequestLink> // PUT v1/song-requests/link
rotateSongRequestLink(): Promise<SongRequestLink>           // POST v1/song-requests/link/rotate
doneSongRequest(songId: number): Promise<void>              // POST v1/song-requests/songs/{songId}/done
reportSongRequest(requestId: number): Promise<void>         // POST v1/song-requests/{requestId}/report
clearSongRequestBlocks(): Promise<void>                     // DELETE v1/song-requests/blocks
clearSongRequests(): Promise<void>                          // DELETE v1/song-requests

requesterText(requests: SongRequestItem[]): string
requestCount(songs: RequestedSong[]): number                // 신청 수 합계(곡 수가 아님)
requestShareText(url: string): string
defaultRequestName(nickname?: string): string
```

- [ ] **Step 1: 실패하는 테스트**: 경로와 메서드는 `api-paths.test.ts`처럼 `axiosIns`를 가짜로 바꿔 확인. `requesterText`: 1명 `민수`, 2명 `민수, 지은`, 4명 `민수, 지은 외 2명`, 이름 있는 사람이 `익명`보다 앞. `requestCount`는 2명+1명 → 3. `defaultRequestName`: `Anonymous`·undefined·`(알수없음)` → `''`, 10자 → 앞 8자(이모지가 반으로 잘리지 않게 `[...s]`).
- [ ] **Step 2:** Run `npx jest songRequest` → 모듈이 없어 FAIL
- [ ] **Step 3:** 구현한다.
- [ ] **Step 4:** Run `npx jest songRequest && npx tsc --noEmit` → PASS
- [ ] **Step 5: Commit** `feat(song-request): 신청곡 API`

### Task A2: 놀이터 카드와 화면 길

**Files:** Create `src/components/module/SongRequestCard.tsx`, `src/screens/playground/SongRequestScreen.tsx`(제목만 있는 화면, A3에서 채움); Modify `PlaygroundScreen.tsx`(`PlaygroundGameCards` 위, `onRefresh`에 `songRequests` 추가), `navigations.ts`, `types/navigation.ts`, `PlaygroundStackNavigator.tsx`, `App.tsx`; Test `__tests__/songRequestCard.test.tsx`, `__tests__/playgroundScreen.test.tsx`(새 API 가짜 추가)

**Interfaces — Produces:** `PLAYGROUND_SONG_REQUESTS: '_PlaygroundSongRequests'`(params `undefined`, 헤더 `신청곡`), `deepLinkNavigations.REQUESTS: 'requests'`, `<SongRequestCard onPress={() => void} />`

- [ ] **Step 1: 실패하는 테스트**: 링크 없음 → `친구에게 신청곡 받기`와 `설치 없이 링크로 곡을 보내 줘요`. 신청 3개 → `받은 신청곡 3`. 링크 있고 신청 0 → `아직 신청곡이 없어요`. 404 → 아무것도 안 그림. 500 → 카드가 있고 눌림. 화면에 돌아오면(`useFocusEffect`) 다시 읽음. 당겨서 새로고침하면 `songRequests`도 새로 읽음.
- [ ] **Step 2:** Run `npx jest songRequestCard playgroundScreen` → FAIL
- [ ] **Step 3:** 구현한다. `retry: false`, 404 판별은 `PlaygroundGameCards`의 `statusOf`를 export해서 쓴다. `App.tsx`의 놀이터 `screens`에 `[PLAYGROUND_SONG_REQUESTS]: {path: deepLinkNavigations.REQUESTS}`.
- [ ] **Step 4:** Run `npx jest && npx tsc --noEmit` → PASS
- [ ] **Step 5: Commit** `feat(song-request): 놀이터 신청곡 카드`

### Task A3: 신청곡 화면

**Files:** Modify `SongRequestScreen.tsx`; Create `src/components/message/SongRequestSheet.tsx`; Test `__tests__/songRequestScreen.test.tsx`

**Interfaces — Produces:** `SongRequestSheet`의 `mode`: `{kind: 'menu' | 'pick', song: RequestedSong} | {kind: 'qr'} | {kind: 'settings'} | null`, `onClose()`. 이 작업은 `menu`와 `pick`만, 나머지 둘은 A4.

- [ ] **Step 1: 실패하는 테스트**
  - 링크 없음: 이름 칸에 별명이 미리 들어 있고, 비우면 `링크 만들기`가 막힌다. 누르면 `putSongRequestLink({displayName})` 뒤 목록 화면. 게스트가 누르면 `goLogin`이고 API는 안 부른다.
  - 목록: 곡, `TJ 번호`, 신청한 사람 글. 신청 0이면 `링크를 보내면 여기에 신청곡이 모여요`.
  - `링크 공유`: `Share.share({message: requestShareText(url)})`. 링크가 닫혀 있으면 `지금은 신청을 받지 않아요`가 보이고 `링크 공유`·`QR`이 막힌다.
  - `불렀어요`: `postSing` → `doneSongRequest` 순서, 목록 다시 읽기, `['explore']` 새로고침. 두 번 눌러도 각각 1번. `doneSongRequest`가 실패하면 토스트가 뜨고 곡이 남고 다시 누를 수 있다.
  - `담기`: `addKeep(songId)`, 결과가 true면 `보관함에 담았어요`, 신청은 남는다.
  - `⋯`: `지우기`는 `postSing` 없이 `doneSongRequest`. `신고하고 그만 받기`는 한 명이면 바로 `reportSongRequest(requestId)`, 여럿이면 별명 목록에서 고른 사람의 `requestId`. 끝나면 `이 사람의 신청은 더 안 받아요`.
  - `하나 뽑기`: 목록 중 한 곡을 크게 보이고 `다시 뽑기`는 두 곡 이상이면 다른 곡. 서버 호출 없음. 신청 0이면 버튼이 없다.
  - 읽기 실패: `불러오지 못했어요`와 `다시 시도`.
- [ ] **Step 2:** Run `npx jest songRequestScreen` → FAIL
- [ ] **Step 3:** 구현한다. 처리 중인 곡은 `useRef<Set<number>>`로 막는다(`useSing`과 같은 이유). 실패 글은 모두 `잠시 후 다시 시도해 주세요`. `logButtonClick` 이름: `song_request_create`, `song_request_share`, `song_request_sing`, `song_request_pick`.
- [ ] **Step 4:** Run `npx jest && npx tsc --noEmit` → PASS
- [ ] **Step 5: Commit** `feat(song-request): 받은 신청곡 화면`

### Task A4: QR과 설정

**Files:** Create `src/components/module/QrCode.tsx`; Modify `SongRequestSheet.tsx`, `SongRequestScreen.tsx`(헤더 오른쪽 `설정`), `package.json`; Test `__tests__/songRequestScreen.test.tsx`, `__tests__/qrCode.test.tsx`

**Interfaces — Produces:** `<QrCode value={string} size={number} />`: 오류 정정 `M`, 둘레 여백 4칸, `Svg` 안에 흰 `Rect`와 검은 `Path` 하나

- [ ] **Step 1: 실패하는 테스트**
  - `QrCode`: `viewBox`가 `0 0 n+8 n+8`(n은 `getModuleCount()`), 검은 칸 수가 `isDark` 합계와 같다. 값이 바뀌면 그림이 바뀐다.
  - QR 시트: 이름과 QR이 보이고 `이미지로 공유하기`는 `captureRef` → `Share.open({url})`. 공유 창을 닫은 것은 오류로 보이지 않는다(`MyCardScreen`과 같은 정규식).
  - 설정: 이름 저장, `신청 받기` 스위치 → `putSongRequestLink({isOpen})`(실패하면 스위치가 되돌아감), `새 링크 만들기`는 `옛 링크는 바로 닫혀요. 새로 만들까요?`를 확인한 뒤에만 `rotateSongRequestLink`, `받은 신청 모두 지우기`는 확인한 뒤에만 `clearSongRequests`, `막은 사람 모두 풀기` → `clearSongRequestBlocks`.
- [ ] **Step 2:** Run `npx jest qrCode songRequestScreen` → FAIL
- [ ] **Step 3:** `npm install qrcode-generator@2.0.4` 뒤 구현한다.
- [ ] **Step 4:** Run `npx jest && npx tsc --noEmit` → PASS
- [ ] **Step 5: Commit** `feat(song-request): QR 공유와 신청곡 설정`

### Task A5: 기기에서 확인하고 PR

- [ ] **Step 1:** 로컬 서버(S4)에 붙여 iOS 시뮬레이터와 안드로이드 에뮬레이터 한 대씩에서 본다: 링크 만들기 → 웹에서 신청 → 목록 → 불렀어요·담기·신고·뽑기·QR·설정, 라이트·다크, 긴 곡 제목, 키보드가 이름 칸을 가리지 않음.
- [ ] **Step 2:** 딥링크: `xcrun simctl openurl <UDID> singsongsangsong://playground/requests`, `adb shell am start -d singsongsangsong://playground/requests`. 앱이 켜져 있을 때와 꺼져 있을 때 모두 신청곡 화면이 열리고 뒤로 가면 놀이터.
- [ ] **Step 3:** 공유한 QR 이미지를 실제로 해독해 링크와 같은지 본다(`zbarimg` 또는 아이폰 카메라).
- [ ] **Step 4:** 내가 띄운 기기를 끈다. 브랜치 전체 리뷰 → PR. 머지는 사용자가 말할 때만.
- [ ] **Step 5: 출시 전에 남는 것(PR에 적는다):** 개인정보 처리방침에 `신청곡을 보낸 사람의 별명·쿠키 값` 한 줄, 실제 폰에서 푸시 도착과 누르기, 스토어 빌드.

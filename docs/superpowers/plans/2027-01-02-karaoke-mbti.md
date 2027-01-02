# 노래방 MBTI · 놀이터 첫 화면 나누기 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 놀이터에 혼자 1분 안에 끝내는 노래방 MBTI(12문제 → 16유형 → 공유·추천)를 넣고, 놀이터 첫 화면을 혼자 놀기 → 친구랑 노래방에서 → 커뮤니티 순서로 나눈다.

**Architecture:** 점수 계산·유형 표·취향 변환은 화면과 떨어진 순수 함수 파일 하나(`src/utils/mbti.ts`)에 둔다. 화면은 문항 화면과 결과 화면 둘, 결과는 zustand persist로 기기에만 저장한다. 추천과 취향 반영은 이미 있는 `getSimilarSongs`·`usePreference().save`를 부른다. 서버는 바꾸지 않는다.

**Tech Stack:** React Native 0.88 · TypeScript · twrnc · zustand(persist + AsyncStorage) · @tanstack/react-query · react-native-svg(+transformer) · react-native-view-shot · react-native-share · jest

**Spec:** `SingSong-Backend/docs/superpowers/specs/2027-01-02-karaoke-mbti-design.md`

**작업 위치:** 앱 레포 `~/Downloads/프로젝트/SingSong-Frontend`. 워크트리는 그 레포 안에만 만든다:
`git -C ~/Downloads/프로젝트/SingSong-Frontend fetch origin main && git -C ~/Downloads/프로젝트/SingSong-Frontend worktree add ~/Downloads/프로젝트/SingSong-Frontend/.claude/worktrees/karaoke-mbti -b claude/karaoke-mbti origin/main`
(로컬 main 체크아웃은 #108에 멈춰 있다 — 반드시 `origin/main`에서 딴다.) 아래 경로는 모두 이 워크트리 기준. 마무리는 PR 생성까지, 머지는 사용자가 말할 때만.

## Global Constraints

- 새 의존성 없음.
- 서버·DB 변경 없음.
- 유형 그림(새로 넣는 소품 파일) 합쳐 300KB 이하.
- 화면 글은 모두 `t()`/`msg()`를 거치고, 새 한국어 키는 `src/i18n/{en,id,ja,th,vi,zh,zhTW}.ts` 7개 파일 모두에 넣는다(`__tests__/i18n.test.ts`가 빠진 키를 잡는다).
- 누르기 전에는 취향을 저장하지 않는다. `singGender`는 보내지 않는다.
- 결과(코드·점수)는 기기에만 저장한다.
- 옛 서버에서 퀴즈·월드컵을 숨기는 기존 동작(`server: true`)을 유지한다.
- 시뮬레이터는 띄우기 전에 켜진 기기와 8081 포트를 확인하고(다른 세션과 같이 쓴다), 끝나면 내가 띄운 기기는 끈다.

## Review Focus

1. 추천이 빈 배열이거나 실패(씨앗 곡이 운영에서 지워짐, 통신 끊김) → 유형 결과·공유는 그대로 보이고 추천 칸만 "불러오지 못했어요 · 다시". (Task 5)
2. 기기에 저장된 결과가 깨졌거나 모르는 코드 → 놀이터 카드는 "시작하기"로, 결과 화면은 열리지 않는다. (Task 1·4)
3. 문항 도중 뒤로 나가거나 앱을 끔 → 이전에 저장된 결과는 그대로, 다시 들어오면 1번 문제부터. (Task 4)
4. 공유 시트를 그냥 닫음 → 오류 알림이 뜨지 않는다. (Task 5)
5. 취향 반영이 실패 → 실패 안내가 보이고 버튼을 다시 누를 수 있다. 성공하면 버튼이 "반영했어요"로 바뀌고 다시 눌리지 않는다. (Task 5)

---

### Task 1: 유형 계산 (`src/utils/mbti.ts`)

**Files:**
- Create: `src/utils/mbti.ts`
- Test: `__tests__/mbti.test.ts`

**Interfaces — Produces:**

```ts
export type Axis = 0 | 1 | 2 | 3;                  // 분위기, 음역, 선곡, 무대
export const LETTERS = [['E','I'],['H','L'],['N','O'],['S','T']] as const;
export type Choice = 0 | 1;                         // 0 = 첫 글자 쪽
export type MbtiCode = string;                      // 'EHNS' 등 16개
export interface MbtiQuestion {
  axis: Axis;
  text: string;                                     // msg() 한국어 키
  options: [string, string];                        // 곡 문항이면 빈 문자열 두 개
  songs?: [number, number];                         // 곡 문항만: 보기별 songId
}
export const QUESTIONS: MbtiQuestion[];             // 12개, 화면에 나오는 순서 그대로
export const CODES: MbtiCode[];                     // 16개
export const isCode: (v: unknown) => v is MbtiCode;
export const codeOf: (answers: Choice[]) => MbtiCode;            // 길이 12가 아니면 throw
export const percentsOf: (answers: Choice[]) => [number, number, number, number]; // 첫 글자 쪽 비율 0·33·67·100
export const seedsOf: (answers: Choice[]) => number[];           // 곡 문항 3개에서 고른 songId 3개
export const prefOf: (code: MbtiCode) => {vocalRange: 'high' | 'low'; preferEasy: boolean; tags: string[]};
export const matchOf: (code: MbtiCode) => MbtiCode;              // 무대 글자만 뒤집은 코드
export const groupOf: (code: MbtiCode) => 'EH' | 'EL' | 'IH' | 'IL';
export const TYPE_NAME: Record<MbtiCode, string>;                // msg() 한국어 키
export const TYPE_LINE: Record<MbtiCode, string>;                // msg() 한국어 키, 설명 두 문장
export const AXIS_LABEL: [string, string][];                     // [['신나게','잔잔하게'],['고음','편한 음'],['요즘 노래','추억 노래'],['주인공','탬버린']]
```

문항(보기 0이 첫 글자 쪽). 화면 순서는 축이 섞이게 **1,4,7,10,2,5,8,11,3,6,9,12**:

| # | 축 | 질문 | 보기 0 | 보기 1 |
|---|---|---|---|---|
| 1 | 분위기 | 노래방 문을 열자마자 | 신나는 곡으로 바로 달린다 | 잔잔한 곡으로 목부터 푼다 |
| 2 | 분위기 | 둘 중 뭐 부를래? | (곡 E) | (곡 I) |
| 3 | 분위기 | 10분 남았다. 마지막 곡은 | 다 같이 뛰는 곡 | 여운이 남는 곡 |
| 4 | 음역 | 하이라이트 고음이 다가온다 | 원키로 지른다 | 키를 내린다 |
| 5 | 음역 | 둘 중 뭐 부를래? | (곡 H) | (곡 L) |
| 6 | 음역 | 점수가 낮게 나왔다 | 그래도 다음 곡은 고음 | 내 음역 곡으로 만회 |
| 7 | 선곡 | 예약 목록 첫 곡은 | 이번 달 차트에 있는 노래 | 학창 시절에 부르던 노래 |
| 8 | 선곡 | 둘 중 뭐 부를래? | (곡 N) | (곡 O) |
| 9 | 선곡 | 친구가 처음 듣는 노래를 불렀다 | 무슨 노래야? 바로 담는다 | 역시 아는 노래가 최고 |
| 10 | 무대 | 친구가 부르는 중이다 | 화음 넣으며 같이 부른다 | 탬버린 들고 리액션 |
| 11 | 무대 | 리모컨은 | 내 손에 있다 | 누가 잡든 상관없다 |
| 12 | 무대 | "한 곡 더!" 소리가 들린다 | 마이크를 다시 잡는다 | 다음 사람을 밀어준다 |

`TYPE_NAME`은 spec의 16유형 표 그대로. `TYPE_LINE`은 이름에 맞는 두 문장(각 25자 안팎, 반말·놀리는 말 금지)을 쓰고 PR 본문에 16개를 표로 붙인다(사용자가 고친다).
`prefOf`: spec의 축 표 그대로 — E→`dance`, I→`ballads`, O→`classics` 추가, N은 태그 추가 없음; H→`high`·`false`, L→`low`·`true`.
곡 문항의 `songs`는 이 Task에서는 `[0, 0]`으로 두고 Task 2에서 채운다.

- [ ] **Step 1: 실패하는 테스트 작성** (`__tests__/mbti.test.ts`)

```ts
const all0 = Array(12).fill(0) as Choice[];
it('12문제, 축마다 3문제, 축마다 곡 문항 1개(무대 축 제외)', () => {
  expect(QUESTIONS).toHaveLength(12);
  [0, 1, 2, 3].forEach(a => expect(QUESTIONS.filter(q => q.axis === a)).toHaveLength(3));
  [0, 1, 2].forEach(a => expect(QUESTIONS.filter(q => q.axis === a && q.songs)).toHaveLength(1));
  expect(QUESTIONS.filter(q => q.axis === 3 && q.songs)).toHaveLength(0);
});
it('모두 보기 0이면 EHNS, 모두 보기 1이면 ILOT', () => {
  expect(codeOf(all0)).toBe('EHNS');
  expect(codeOf(Array(12).fill(1))).toBe('ILOT');
});
it('축에서 2:1이면 많은 쪽 글자', () => {
  const a = [...all0]; const i = QUESTIONS.findIndex(q => q.axis === 3); a[i] = 1;
  expect(codeOf(a)).toBe('EHNS');
  expect(percentsOf(a)[3]).toBe(67);
});
it('4096가지 답에서 16유형이 모두 나온다', () => { /* 0..4095 비트로 답을 만들어 Set 크기 16 */ });
it('답이 12개가 아니면 던진다', () => expect(() => codeOf([0, 1])).toThrow());
it('prefOf', () => {
  expect(prefOf('EHNS')).toEqual({vocalRange: 'high', preferEasy: false, tags: ['dance']});
  expect(prefOf('ILOT')).toEqual({vocalRange: 'low', preferEasy: true, tags: ['ballads', 'classics']});
});
it('matchOf는 무대 글자만 뒤집는다', () => expect(matchOf('EHNS')).toBe('EHNT'));
it('groupOf', () => expect(groupOf('ILOT')).toBe('IL'));
it('isCode는 모르는 값을 거른다', () => {
  expect(isCode('EHNS')).toBe(true); expect(isCode('ABCD')).toBe(false); expect(isCode(undefined)).toBe(false);
});
it('유형 16개 모두 이름과 설명이 있다', () => CODES.forEach(c => { expect(TYPE_NAME[c]).toBeTruthy(); expect(TYPE_LINE[c]).toBeTruthy(); }));
it('seedsOf는 곡 문항에서 고른 곡 3개', () => expect(seedsOf(all0)).toHaveLength(3));
```

- [ ] **Step 2: 실패 확인** — `npx jest __tests__/mbti.test.ts` → FAIL(모듈 없음)
- [ ] **Step 3: `src/utils/mbti.ts` 구현** (위 Interfaces·표 그대로)
- [ ] **Step 4: 통과 확인** — `npx jest __tests__/mbti.test.ts` → PASS
- [ ] **Step 5: Commit** — `feat(mbti): 노래방 MBTI 유형 계산과 문항`

### Task 2: 씨앗 곡 6개 넣기

**Files:**
- Modify: `src/utils/mbti.ts` (곡 문항 3개의 `songs`)
- Modify: `__tests__/mbti.test.ts`

- [ ] **Step 1: 곡 고르기.** 운영 차트에서 고른다(백엔드 `router/router.go`의 chart 경로를 운영 주소로 호출, 읽기만). 기준: 6곡 모두 차트 상위 100위 안·가수가 서로 다름·TJ 번호 있음.
  - 곡 E: 태그 `dance`가 붙은 곡 / 곡 I: 태그 `ballads`
  - 곡 H: 태그 `high` / 곡 L: 태그 `low` 또는 쉬운 곡
  - 곡 N: 발매 1년 이내 / 곡 O: 태그 `classics`이고 발매 10년 이상
- [ ] **Step 2: 운영에서 확인.** 6곡 ID 각각으로 `GET /api/v1/recommend/similar?songIds=<E>,<H>,<N>` 형태의 조합 2가지(전부 보기 0 / 전부 보기 1)를 불러 곡이 5개 이상 오는지 본다. 모자라면 곡을 바꾼다.
- [ ] **Step 3: 테스트 추가** — `QUESTIONS`의 곡 문항 `songs` 6개가 모두 0보다 크고 서로 다르다; `seedsOf(all0)`이 `[E, H, N]` ID와 같다.
- [ ] **Step 4:** `npx jest __tests__/mbti.test.ts` → PASS
- [ ] **Step 5: Commit** — `feat(mbti): 추천 씨앗 곡`. 고른 6곡(제목·가수)을 PR 본문에 적는다(사용자가 바꿀 수 있게).

### Task 3: 기록 속성 · 결과 저장 · 그림

**Files:**
- Modify: `src/utils/amplitude.ts` — `logTrack(name: string, props?: Record<string, string | number>)`
- Create: `src/store/useMbtiStore.ts`
- Create: `src/assets/svg/mbti/<prop>.svg` 16개
- Create: `src/components/module/MbtiFigure.tsx`
- Test: `__tests__/mbtiStore.test.ts`, `__tests__/mbtiFigure.test.tsx`

**Interfaces — Consumes:** Task 1의 `MbtiCode`, `isCode`, `groupOf`, `Choice`, `codeOf`, `percentsOf`.

**Interfaces — Produces:**

```ts
// useMbtiStore (persist 이름 'mbti', AsyncStorage — usePartyStore와 같은 방식)
interface MbtiState {
  code: MbtiCode | null;
  percents: [number, number, number, number] | null;
  seeds: number[];
  save: (answers: Choice[]) => MbtiCode;   // codeOf·percentsOf·seedsOf 결과를 저장하고 코드를 돌려준다
}
export const savedCode: (s: Pick<MbtiState, 'code'>) => MbtiCode | null; // isCode가 아니면 null

// MbtiFigure
export const GROUP_COLOR: Record<'EH' | 'EL' | 'IH' | 'IL', string>; // '#FF7A59' '#F5B83D' '#8B93F8' '#2BB3A3'
export const MbtiFigure: React.FC<{code: MbtiCode; size: number}>;   // 그룹 색 동그라미 + 캐릭터 + 소품
```

그림 규칙: 코드 끝 글자 S → `assets/svg/singsong.svg`, T → `assets/svg/sangsong.svg`(기존 파일 그대로 import). 유형별 소품은 `MbtiFigure.tsx` 안의 표 `ART: Record<MbtiCode, {Prop: SvgComponent; full?: SvgComponent}>` 하나로 관리하고, `full`이 있으면 캐릭터·소품 대신 그것만 그린다(나중에 사용자가 통그림을 줄 때 쓰는 칸 — 지금은 모두 비움).
소품 16개(단순한 도형, 검은 외곽선 6px, 캐릭터의 오른손 근처에 오게 배치): EHNS 번개 · EHNT 응원봉 · EHOS 전기기타 · EHOT 손나팔 · ELNS 선글라스 · ELNT 탬버린 · ELOS 반짝이 넥타이 · ELOT 짝짝이 · IHNS 초승달 · IHNT 엄지척 · IHOS 깨진 하트 · IHOT 손수건 · ILNS 헤드폰 · ILNT 음표 · ILOS 찻잔 · ILOT 카세트테이프.

- [ ] **Step 1: 실패하는 테스트** — `save(all0)` 뒤 `code === 'EHNS'`, `percents`가 `[100,100,100,100]`, `seeds` 길이 3; `savedCode({code: 'XXXX' as any})`는 `null`; `MbtiFigure`가 16개 코드 모두에서 렌더되고 `accessibilityLabel`이 유형 이름을 담는다.
- [ ] **Step 2:** `npx jest __tests__/mbtiStore.test.ts __tests__/mbtiFigure.test.tsx` → FAIL
- [ ] **Step 3: 구현** (`logTrack`은 `amplitude.track(name, props)`; 기존 호출부는 손대지 않는다)
- [ ] **Step 4:** 위 jest → PASS, `du -ck src/assets/svg/mbti | tail -1` → 300 이하
- [ ] **Step 5: Commit** — `feat(mbti): 결과 저장, 유형 그림, 기록 속성`

### Task 4: 문항 화면

**Files:**
- Create: `src/screens/playground/MbtiScreen.tsx`
- Modify: `src/constants/navigations.ts` — `PLAYGROUND_MBTI: '_PlaygroundMbti'`, `PLAYGROUND_MBTI_RESULT: '_PlaygroundMbtiResult'`
- Modify: `src/types/navigation.ts` — 둘 다 `undefined` 파라미터
- Modify: `src/navigations/stack/PlaygroundStackNavigator.tsx` — 문항 화면 등록(결과 화면은 Task 5에서 등록)
- Test: `__tests__/mbtiScreen.test.tsx`

**Interfaces — Consumes:** `QUESTIONS`, `Choice`, `useMbtiStore().save`, `MbtiFigure`, `CODES`, `logTrack`, `SongName`(`src/hooks/useSongName` — 곡 문항의 제목·가수 표시에 쓴다).

화면 동작:
- 시작 상태: 싱송·생송 그림, 제목 "나는 노래방에서 어떤 타입?", 칩 "12문제"·"1분", 시작 버튼, 16유형 미리보기 4×4(`MbtiFigure` size 56 + 코드, 누르지 않는 장식). 시작을 누르면 `logTrack('mbti_start')`.
- 문항 상태: 진행 막대와 "3 / 12", 질문, 보기 카드 2개. 고르면 `logTrack('mbti_answer', {no})` 뒤 350ms 잠금 후 다음 문항. 헤더 뒤로 가기는 앞 문항으로(1번에서는 시작 상태로), 시작 상태에서는 화면을 닫는다.
- 12번째를 고르면 `save(answers)` → `logTrack('mbti_complete', {code})` → `navigation.replace(PLAYGROUND_MBTI_RESULT)`.
- 답은 화면 state에만 둔다(도중에 나가면 버린다).

- [ ] **Step 1: 실패하는 테스트**
  - 시작을 누르고 보기 0을 12번 누르면 `replace`가 결과 화면 이름으로 불리고 스토어 `code`가 `'EHNS'`.
  - 3번 고른 뒤 화면을 unmount하면 스토어 `code`가 이전 값 그대로(Review Focus 3).
  - 2번째 문항에서 뒤로를 누르면 "1 / 12"가 보인다.
- [ ] **Step 2:** `npx jest __tests__/mbtiScreen.test.tsx` → FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4:** 위 jest → PASS
- [ ] **Step 5: Commit** — `feat(mbti): 문항 화면`

### Task 5: 결과 화면

**Files:**
- Create: `src/screens/playground/MbtiResultScreen.tsx`
- Modify: `src/navigations/stack/PlaygroundStackNavigator.tsx`
- Test: `__tests__/mbtiResult.test.tsx`

**Interfaces — Consumes:** `useMbtiStore`, `savedCode`, `TYPE_NAME`, `TYPE_LINE`, `AXIS_LABEL`, `LETTERS`, `matchOf`, `prefOf`, `groupOf`, `GROUP_COLOR`, `MbtiFigure`, `getSimilarSongs(songIds, otherArtists)`(`src/api/song-api.ts`), `usePreference().save`, 곡 줄은 `src/screens/llm/SimilarSongsScreen.tsx`가 쓰는 것과 같은 컴포넌트·담기 흐름, 공유는 `MyCardScreen.tsx`의 `captureRef` + `Share.open` 방식과 취소 판별 정규식 그대로.

화면(spec의 결과 그림 순서):
1. 공유 카드(`ref`): 그룹 색 옅은 배경 · `MbtiFigure` size 200 · 코드(자간 넓게) · 풀이 "신나게 · 고음 · 요즘 노래 · 주인공" · 이름 · 설명 · 싱송생송 로고(`WhiteLogoIcon` 등 기존 로고).
2. 축 막대 4개: 양 끝 글자와 라벨, `percents`대로 채움, 이긴 쪽 굵게.
3. 잘 맞는 유형: `matchOf(code)`의 그림(size 64)·코드·이름.
4. "이런 노래 어때요": `useQuery(['mbtiSongs', seeds], () => getSimilarSongs(seeds, true))`. 로딩은 스피너, 실패·빈 배열은 "불러오지 못했어요" + "다시"(refetch). 곡을 누르면 `logTrack('mbti_song_click')` 뒤 곡 화면.
5. 버튼: "카드 공유"(`logTrack('mbti_share', {code})`), "내 취향에 반영"(아래 한 줄 "음역·쉬운 곡·태그 취향이 이 결과로 바뀌어요"; 누르면 `save(prefOf(code))`, 성공 시 `logTrack('mbti_apply_pref')`·버튼이 "반영했어요"로 바뀌고 비활성, 실패 시 `showToast(t('잠시 후 다시 시도해 주세요'))`), "다시 하기"(`logTrack('mbti_retry')` → `replace(PLAYGROUND_MBTI)`).
6. `savedCode`가 `null`이면 아무것도 그리지 않고 `replace(PLAYGROUND_MBTI)`.

- [ ] **Step 1: 실패하는 테스트** (`getSimilarSongs`·`usePreference`·`react-native-share`·`react-native-view-shot`은 jest mock)
  - 스토어에 `EHNS`가 있으면 코드·`t(TYPE_NAME.EHNS)`·잘 맞는 유형 `EHNT`가 보인다.
  - `getSimilarSongs`가 reject → "불러오지 못했어요"가 보이고 코드·공유 버튼은 그대로; "다시"를 누르면 한 번 더 불린다. 빈 배열도 같은 안내(Review Focus 1).
  - 반영 버튼을 누르기 전에는 `save`가 불리지 않는다. 누르면 `{vocalRange: 'high', preferEasy: false, tags: ['dance']}`로 한 번 불리고 `singGender` 키가 없다.
  - `save`가 `false`를 돌려주면 버튼이 그대로 눌린다; `true`면 "반영했어요"이고 다시 눌러도 `save` 호출 수가 1(Review Focus 5).
  - `Share.open`이 `User did not share`로 reject → `Alert.alert`가 불리지 않는다(Review Focus 4).
  - 스토어 `code`가 `'XXXX'`면 `replace`가 문항 화면 이름으로 불린다(Review Focus 2).
- [ ] **Step 2:** `npx jest __tests__/mbtiResult.test.tsx` → FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4:** 위 jest → PASS
- [ ] **Step 5: Commit** — `feat(mbti): 결과 화면 — 공유, 추천, 취향 반영`

### Task 6: 놀이터 첫 화면 나누기

**Files:**
- Modify: `src/screens/playground/PlaygroundScreen.tsx`
- Modify: `src/components/module/PlaygroundGameCards.tsx`
- Create: `src/components/module/MbtiCard.tsx`
- Test: `__tests__/playgroundHome.test.tsx` (기존 `__tests__/game.test.tsx`·`partyScreens.test.tsx`가 놀이터 홈을 그리면 거기에 더한다)

**Interfaces — Consumes:** `useMbtiStore`, `savedCode`, `MbtiFigure`, `SectionTitle`, `RoomCard`, `logTrack`.

순서(spec의 첫 화면 그림 그대로):
1. `SectionTitle` "혼자 놀기" → `MbtiCard` → 이번 주 플리 배너 → 월드컵·퀴즈 타일 2개(기존 아이콘·문구·퀴즈 상태 글 그대로, 2칸 가로 배치)
2. `SectionTitle` "친구랑 노래방에서" → `RoomCard`(+코드로 들어가기) → 아이콘 6개(누가 먼저·노래 뽑기·벌칙 룰렛·사다리·다음 곡 주제·듀엣 짝꿍) → 오늘 멤버 → `InlineBanner`
3. `SectionTitle` "커뮤니티" → 핫게시글 3개 · 전체 보기

`PlaygroundGameCards`를 `SoloGames`(배너 + 월드컵·퀴즈)와 `PartyGames`(아이콘 6개 + 멤버) 두 export로 나눈다. `GAMES`에 `solo: true`를 월드컵·퀴즈에 붙여 가른다. 옛 서버(`oldServer`)면 월드컵·퀴즈 타일은 지금처럼 숨긴다.
`MbtiCard`: `savedCode`가 없으면 싱송·생송 그림 + "노래방 MBTI" + "1분 · 12문제" → `PLAYGROUND_MBTI`; 있으면 `MbtiFigure` + "내 유형 {code}" + "다시 보기" → `PLAYGROUND_MBTI_RESULT`.
타일·카드를 누를 때마다 `logTrack('playground_tile_click', {name})` — name은 `mbti`·`playlist`·`worldcup`·`quiz`·`room`·`order`·`pick`·`penalty`·`ladder`·`topic`·`duet`·`members`·`community`.

- [ ] **Step 1: 실패하는 테스트**
  - "혼자 놀기"·"친구랑 노래방에서"·"커뮤니티" 제목이 이 순서로 나온다(렌더 트리에서 위치 비교).
  - 스토어가 비었으면 "1분 · 12문제", `EHNS`면 "내 유형 EHNS"; 누르면 각각 문항·결과 화면으로 `push`.
  - 퀴즈 API가 404면 월드컵·퀴즈 타일이 없고 MBTI 카드와 아이콘 6개는 있다.
  - 사다리 아이콘을 누르면 `logTrack`이 `('playground_tile_click', {name: 'ladder'})`로 불린다.
- [ ] **Step 2:** `npx jest __tests__/playgroundHome.test.tsx` → FAIL
- [ ] **Step 3: 구현**
- [ ] **Step 4:** `npx jest` 전체 → PASS(기존 놀이터 테스트 포함)
- [ ] **Step 5: Commit** — `feat(playground): 혼자 놀기 · 같이 놀기 · 커뮤니티로 나누기`

### Task 7: 번역

**Files:**
- Modify: `src/i18n/{en,id,ja,th,vi,zh,zhTW}.ts`
- Modify: `__tests__/i18n.test.ts` (필요하면)

- [ ] **Step 1:** `npx jest __tests__/i18n.test.ts` → 새 키가 빠졌다고 FAIL하는지 본다. 이 테스트가 `mbti.ts`의 `msg()` 키(질문·보기·유형 이름·설명·축 라벨)를 못 잡으면, 그 상수들의 모든 문자열이 7개 언어 표에 있는지 보는 테스트를 `__tests__/mbti.test.ts`에 더한다.
- [ ] **Step 2:** 7개 파일에 번역을 넣는다. 유형 이름은 공유 카드에서 두 줄을 넘지 않게 언어마다 24자 이내.
- [ ] **Step 3:** `npx jest` 전체 → PASS
- [ ] **Step 4: Commit** — `feat(mbti): 7개 언어 번역`

### Task 8: 확인과 PR

- [ ] **Step 1:** `npm run lint` → 오류 0, `npx tsc --noEmit` → 오류 0, `npx jest` → 전부 PASS
- [ ] **Step 2: 시뮬레이터로 직접 본다**(iOS, 운영 서버, 게스트 상태). 확인할 것과 스크린샷:
  - 놀이터 첫 화면 세 칸 순서
  - 시작 → 12문제 → 결과(그림·코드·막대·잘 맞는 유형·추천 곡)
  - 카드 공유 시트가 뜨고 이미지에 캐릭터·코드·이름·로고가 있다; 닫아도 오류 알림 없음
  - "내 취향에 반영" → 홈의 지금 부를 노래가 바뀐다
  - 놀이터로 돌아오면 카드가 "내 유형 …"
  - 앱 언어를 영어·일본어로 바꿔 결과 카드 글이 넘치지 않는지
  - 끝나면 내가 띄운 기기를 끈다
- [ ] **Step 3:** 앰플리튜드에서 방금 기기의 `mbti_start`·`mbti_complete`·`mbti_share`·`playground_tile_click`(name 속성)이 찍혔는지 본다.
- [ ] **Step 4: PR 생성**(`claude/karaoke-mbti` → `main`). 본문: 스크린샷, 16유형 이름·설명 표, 씨앗 곡 6개, "서버 변경 없음 · 다음 묶음 버전으로 출시", 확인하지 못한 것. 머지하지 않는다.
- [ ] **Step 5:** 백엔드 spec 문서 끝에 "앱 PR #번호, 확인 결과" 한 줄을 더하고 커밋.

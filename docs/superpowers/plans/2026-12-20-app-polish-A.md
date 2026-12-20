# 앱 다듬기 (묶음 A) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 사용자가 짚은 앱의 막힌 곳 8가지(A1~A8)를 앱만 고쳐 해결한다.

**Architecture:** React Native 앱(`SingSong-Frontend`) 안에서만 바뀐다. 서버 API는 그대로. 순수 로직은 `src/utils`에 함수로 빼 Jest로 검증하고, 화면은 기존 `__tests__/*.test.tsx`의 렌더 테스트 방식(react-test-renderer + jest.mock API)을 따른다.

**Tech Stack:** React Native, TypeScript, zustand(+persist, AsyncStorage), @tanstack/react-query, Jest.

**Spec:** `SingSong-Backend/docs/superpowers/specs/2026-12-20-keep-list-public-and-polish-design.md` (묶음 A)

**작업 위치:** `SingSong-Frontend` 레포 안 `.claude/worktrees/app-polish-a` 워크트리, 브랜치 `claude/app-polish-a`. 시작 전에 그 레포의 CLAUDE.md를 읽는다.

## Global Constraints

- 서버 변경 없음. 새 의존성 추가 없음.
- 문구는 스펙 그대로: "아직 평가가 없어요. 근처에서 앱을 켜면 평가할 수 있어요", "✓ 불렀어요", "몰라요", "다른 곡 보기".
- 색은 `designatedColor` 상수만 쓴다.
- 오늘 멤버 만료: 저장 시각 기준 **다음 KST 06:00**.
- 검증: `npx jest` 전체 통과 + `npx tsc --noEmit` 통과.

## Review Focus

1. 추천과 보관곡에 같은 곡이 있으면 한 번만, `kept: true`로 보여야 한다 → Task 1 테스트.
2. 새벽 3시에 멤버를 넣었다면 같은 날 06:00에 비워져야 한다(다음 날 06:00이 아님) → Task 3 테스트.
3. 취향 성별이 `any`면 핫 트렌딩은 혼성(MIXED)으로 열린다 → Task 6 테스트.
4. 사용자가 나이대 탭을 바꾼 뒤 당겨서 새로고침해도 고른 탭이 유지돼야 한다 → Task 6 테스트.
5. 보관함 시트를 취소하면(`addKeep`이 `null`) ☆가 바뀌지 않아야 한다 → Task 5 테스트.

---

### Task 1: A1 — 추천을 보관곡보다 앞에, 다른 곡 보기 누르면 맨 앞으로

**Files:**
- Modify: `src/utils/singNow.ts` (`mergeSingNow`)
- Modify: `src/components/module/SingNowModule.tsx`
- Test: `__tests__/singNow.test.tsx`

**Interfaces:**
- Produces: `mergeSingNow(keeps: Song[], recs: Song[]): SingNowItem[]` — 추천 먼저, 그다음 보관곡. 같은 `songId`는 앞의 것(추천)을 남기되 보관곡에도 있으면 `kept: true`. 최대 30개(그대로).

- [ ] **Step 1: 기존 순서 테스트를 새 규칙으로 고친다**

```ts
const out = mergeSingNow([keep(1), keep(2)], [rec(2, '발라드라서'), rec(3, '이별 노래')]);
expect(out.map(x => x.songId)).toEqual([2, 3, 1]);
expect(out[0].kept).toBe(true);        // 추천이면서 보관곡
expect(out[0].reason).toBe('발라드라서');
expect(out[1].kept).toBe(false);
expect(mergeSingNow(Array.from({length: 40}, (_, i) => keep(i)), [])).toHaveLength(30);
```

- [ ] **Step 2: 테스트 추가 — 다른 곡 보기 후 목록이 맨 앞으로**

`'다른 곡 보기를 누르면 새 추천을 받아 목록을 맨 앞으로 돌린다'`: `getSingNow` 두 번째 응답을 다른 곡으로 mock, `singnow-more` 누름 → `getSingNow` 2회 호출, 가로 FlatList의 `scrollToOffset`이 `{offset: 0, animated: true}`로 호출됨(FlatList ref를 `jest.spyOn`으로 확인하거나 `scrollToOffset` mock).

- [ ] **Step 3: 실패 확인** — Run: `npx jest __tests__/singNow.test.tsx` → 순서 assertion과 스크롤 assertion FAIL.

- [ ] **Step 4: 구현** — `mergeSingNow`는 보관곡 id 집합을 만들어 추천에 `kept` 표시 후 `[...recs, ...keeps]`로 중복 제거. `SingNowModule`은 FlatList ref를 두고 "다른 곡 보기" `onPress`에서 `await refetchSingNow()` 뒤 `scrollToOffset({offset: 0, animated: true})`.

- [ ] **Step 5: 통과 확인** — Run: `npx jest __tests__/singNow.test.tsx` → PASS.

- [ ] **Step 6: Commit** — `git commit -m "fix(home): 다른 곡 보기가 새 추천을 맨 앞에 보여준다"`

### Task 2: A2 — 보관함 `⋯` 버튼

**Files:**
- Modify: `src/components/module/keep/KeepListChips.tsx`
- Modify: `src/screens/keep/KeepScreen.tsx` (칩의 `onLongPress`가 여는 메뉴를 `⋯`도 연다)
- Test: `__tests__/keepLists.test.tsx`

**Interfaces:**
- Produces: `KeepListChips` prop `onMore: (list: KeepListItem) => void`. `⋯` 버튼은 칩 줄 끝(+ 새 보관함 앞), `testID="keeplist-more"`, `accessibilityLabel="보관함 메뉴"`, 누르면 **선택된** 보관함으로 `onMore` 호출. 선택된 보관함이 없으면(`selectedId === null`) 기본 보관함(`lists[0]`).

- [ ] **Step 1: 테스트** — `'⋯ 버튼을 누르면 선택된 보관함 메뉴가 열리고 이름 바꾸기가 보인다'`: KeepScreen 렌더 → `keeplist-more` press → 텍스트 "이름 바꾸기" 존재. 기본 보관함이면 "삭제"는 없음.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/keepLists.test.tsx` → FAIL(testID 없음).
- [ ] **Step 3: 구현** — KeepScreen에서 `onMore`에 `onLongPress`와 같은 핸들러를 넘긴다.
- [ ] **Step 4: 통과 확인** — 같은 명령 PASS.
- [ ] **Step 5: Commit** — `feat(keep): 보관함 메뉴를 여는 ⋯ 버튼`

### Task 3: A3 — 오늘 멤버를 다음 KST 06:00까지 유지

**Files:**
- Modify: `src/store/usePartyStore.ts` (persist + 만료; `shortcut:` 주석 삭제)
- Modify: `src/utils/party.ts` (순수 함수 추가)
- Test: `__tests__/party.test.ts`

**Interfaces:**
- Produces: `partyExpiresAt(savedAtMs: number): number` — `savedAtMs` 이후 처음 오는 KST 06:00의 epoch ms. 스토어 상태에 `savedAt: number` 추가(멤버를 add/remove할 때 갱신). persist 이름 `party-members`, 저장소 AsyncStorage(`useSearchRecentStore`와 같은 `persist` 방식). `onRehydrateStorage`에서 `Date.now() >= partyExpiresAt(savedAt)`이면 `members: []`. 앱이 켜진 채 06:00을 넘기는 경우를 위해 `usePartyStore`를 쓰는 화면(MembersScreen, PlaygroundGameCards)이 포커스될 때 같은 검사를 하는 `expireIfStale(now = Date.now())` 액션을 부른다.

- [ ] **Step 1: 테스트**

```ts
const kst = (s: string) => Date.parse(s + '+09:00');
expect(partyExpiresAt(kst('2026-12-20T21:00:00'))).toBe(kst('2026-12-21T06:00:00'));
expect(partyExpiresAt(kst('2026-12-21T03:00:00'))).toBe(kst('2026-12-21T06:00:00')); // 새벽에 넣으면 같은 날 6시
expect(partyExpiresAt(kst('2026-12-21T06:00:00'))).toBe(kst('2026-12-22T06:00:00'));
```
그리고 스토어: `add('철수')` 후 `expireIfStale(kst(다음 날 06:00))` → `members` 빈 배열; 그 전 시각이면 유지.

- [ ] **Step 2: 실패 확인** — `npx jest __tests__/party.test.ts` → FAIL(함수 없음).
- [ ] **Step 3: 구현** — 위 Interfaces 그대로. 계산은 UTC+9 고정 오프셋(한국은 서머타임 없음).
- [ ] **Step 4: 통과 확인** — `npx jest __tests__/party.test.ts __tests__/partyScreens.test.tsx` PASS (persist가 AsyncStorage를 부르므로 `__tests__/TokenStore.test.ts`처럼 파일 위에서 `jest.mock("@react-native-async-storage/async-storage", ...)`).
- [ ] **Step 5: Commit** — `feat(party): 오늘 멤버를 다음 날 새벽 6시까지 저장`

### Task 4: A4 — 지도 문구

**Files:** Modify `src/components/kono/KonoSheet.tsx:107`; Test `__tests__/konoSheet.test.tsx`

- [ ] **Step 1: 테스트** — 평가 없는 코노 렌더 → 텍스트 `'아직 평가가 없어요. 근처에서 앱을 켜면 평가할 수 있어요'` 존재, `'싱송을 켜 주세요'` 없음.
- [ ] **Step 2: 실패 확인 → Step 3: 문구 교체 → Step 4: 통과 확인** — `npx jest __tests__/konoSheet.test.tsx`
- [ ] **Step 5: Commit** — `fix(kono): 평가 안내 문구를 실제 동작에 맞춤`

### Task 5: A5 — 탐색 행 버튼 글자로 + ☆ 보관

**Files:**
- Modify: `src/components/item/ExploreSongRow.tsx`
- Test: `__tests__/exploreRows.test.tsx`

**Interfaces:**
- Consumes: `addKeep(songId): Promise<boolean|null>`, `removeKeep(songId)` (`src/utils/keepActions.ts`).
- Produces: `ExploreSongRow` 새 선택 props `onAdd?: () => void; added?: boolean` — 주어지면 ☆ 대신 "+ 담기"/"✓ 담았어요" 칩(Task 7이 씀). 없으면 ☆ 칩: `testID={`keep-${songId}`}`, `accessibilityLabel="보관"`, 라벨 `☆`/`★`, 초기값 `song.isKeep`.
- 기존 칩 라벨 `✓` → `✓ 불렀어요`, `?` → `몰라요`. a11y 라벨과 `unknown-${songId}` testID는 유지.

- [ ] **Step 1: 테스트** — (1) 행에 텍스트 "✓ 불렀어요", "몰라요" 존재. (2) `keep-1` press → `addKeep` 1회 호출, `true` 반환 시 라벨 `★`. (3) `addKeep`이 `null` 반환 → 라벨 `☆` 그대로. (4) `isKeep: true`로 렌더 후 press → `removeKeep` 호출.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/exploreRows.test.tsx` FAIL.
- [ ] **Step 3: 구현** — 칩 3개가 한 줄에 들어가게 `Chip`의 좌우 여백만 줄인다(글자 크기 그대로).
- [ ] **Step 4: 통과 확인** — `npx jest __tests__/exploreRows.test.tsx __tests__/explore.test.tsx` PASS.
- [ ] **Step 5: Commit** — `feat(explore): 불렀어요·몰라요를 글자로, 보관 버튼 추가`

### Task 6: A6+A7 — 핫 트렌딩을 내 성별·나이대로 열기

**Files:**
- Modify: `src/utils/chart.ts` (없으면 생성; `__tests__/chart.test.ts`가 import하는 곳 확인)
- Modify: `src/components/module/HotTrendingModule.tsx` (기본값 계산을 함수로 교체, `setSelectedAgeGroup` 호출)
- Modify: `src/components/list/HotTrendingV2.tsx` (로컬 `currentAgeGroup` state 삭제, 스토어 `selectedAgeGroup`을 직접 읽고 탭 누르면 `setSelectedAgeGroup`)
- Test: `__tests__/chart.test.ts`

**Interfaces:**
- Consumes: `usePreference().preference?.singGender: 'male'|'female'|'any'|undefined`.
- Produces: `chartDefaults(chartGender: string | undefined, ageGroup: string, singGender?: 'male'|'female'|'any'): {gender: 'MALE'|'FEMALE'|'MIXED'; ageGroup: string}` — `singGender`가 male/female면 그것, `any`면 MIXED, 없으면 `chartGender`(MALE/FEMALE만 인정, 그 밖은 MIXED). `ageGroup`은 그대로(빈 값이면 `'ALL'`).
- 기본값은 **처음 한 번만** 적용: 모듈에 `applied` ref를 두어, 새로고침으로 차트가 다시 와도 사용자가 고른 성별·나이대를 덮어쓰지 않는다. 취향이 늦게 오면(차트 먼저 도착) 취향이 오는 순간 한 번 더 적용하되, 사용자가 이미 탭을 바꿨으면 건드리지 않는다.

- [ ] **Step 1: 테스트**

```ts
expect(chartDefaults('Unknown', '20', 'male')).toEqual({gender: 'MALE', ageGroup: '20'});
expect(chartDefaults('FEMALE', '30', 'any')).toEqual({gender: 'MIXED', ageGroup: '30'});
expect(chartDefaults('FEMALE', '30', undefined)).toEqual({gender: 'FEMALE', ageGroup: '30'});
expect(chartDefaults('Unknown', '', undefined)).toEqual({gender: 'MIXED', ageGroup: 'ALL'});
```
그리고 렌더 테스트 `'핫 트렌딩이 내 나이대 탭으로 열리고 새로고침해도 고른 탭을 지킨다'`: `getV2Chart`가 `ageGroup: '20'` 반환 → 20대 탭 선택 상태. "30" 탭 누름 → `refreshing` true로 다시 렌더 → 30대 탭 그대로.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/chart.test.ts` FAIL.
- [ ] **Step 3: 구현** — 위 Interfaces대로.
- [ ] **Step 4: 통과 확인** — `npx jest __tests__/chart.test.ts __tests__/homeParts.test.tsx` PASS.
- [ ] **Step 5: Commit** — `fix(chart): 핫 트렌딩을 취향 성별과 내 나이대로 연다`

### Task 7: A8 — 보관함 상세 "어울리는 곡"을 세로 10곡 + 다른 곡 보기

**Files:**
- Modify: `src/components/module/keep/KeepListRecommend.tsx`
- Test: `__tests__/keepLists.test.tsx`

**Interfaces:**
- Consumes: Task 5의 `ExploreSongRow` `onAdd`/`added` props.
- 서버가 주는 20곡(`getKeepListRecommend`)을 10곡씩 `page` 0/1로 나눠 세로 목록(`ExploreSongRow`, 중첩 스크롤을 피하려 FlatList 대신 `map`)으로 보여준다. 헤더 오른쪽 "다른 곡 보기"(`SectionHeader`의 `actionLabel`) → 다음 10곡, 마지막 다음은 처음. 곡이 10곡 이하면 버튼 숨김. 담기 동작(`add`)은 그대로.

- [ ] **Step 1: 테스트** — 추천 20곡 mock → 처음 `곡1`~`곡10` 보이고 `곡11` 없음. "다른 곡 보기" press → `곡11`~`곡20`. 다시 press → `곡1`. 8곡 mock → 버튼 없음. "+ 담기" press → `addKeepListSongs(keepListId, [songId])` 호출, "✓ 담았어요".
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/keepLists.test.tsx` FAIL.
- [ ] **Step 3: 구현.**
- [ ] **Step 4: 통과 확인** — 같은 명령 PASS.
- [ ] **Step 5: Commit** — `feat(keep): 어울리는 곡을 세로 10곡씩, 다른 곡 보기`

### Task 8: 마무리 검증

- [ ] **Step 1:** Run `npx jest` → 모든 suite PASS.
- [ ] **Step 2:** Run `npx tsc --noEmit` → 에러 0.
- [ ] **Step 3:** Run `npx eslint src --ext .ts,.tsx` → 새 경고 없음.
- [ ] **Step 4:** iOS 시뮬레이터로 홈(다른 곡 보기), 보관함(⋯, 어울리는 곡), 탐색(버튼 3개), 지도 시트 문구를 눈으로 확인.
- [ ] **Step 5:** PR 생성(머지는 사용자가 "머지해"라고 할 때만).

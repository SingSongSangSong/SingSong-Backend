# 놀이터 재편 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 놀이터 위쪽을 "출석 칩 → 월드컵 사진 캐러셀 → 뽑기 머신 → 퀴즈·카드 칸"으로 바꾸고 배너·내 기록·아이콘 줄·오늘 해볼 것·코노 지도를 뺀다.

**Architecture:** 앱 레포 SingSong-Frontend의 `src/components/module/PlaygroundGameCards.tsx` 하나를 다시 짠다. 데이터는 기존 `getWorldcupThemes`, `getQuizToday` 쿼리(키 `worldcupThemes`, `quizToday` 유지 — `PlaygroundScreen` 새로고침이 이 키를 무효화한다). 커뮤니티 부분인 `PlaygroundScreen.tsx`는 안 건드린다.

**Tech Stack:** React Native, twrnc, @tanstack/react-query, react-test-renderer + jest.

**Spec:** SingSong-Backend `docs/superpowers/specs/2026-12-19-playground-redesign-design.md`

## Global Constraints

- 백엔드·API 변경 없음. 새 의존성 없음.
- 색은 `designatedColor`만: 퀴즈 `ACCENT`, 월드컵 `SECONDARY`, 뽑기 `TJORANGE`, 카드 `GREEN`. 사진 위 글자는 고정 `rgba(0,0,0,0.55)` 막 + `FIXED_WHITE`.
- 누르는 것마다 `accessibilityRole="button"`, `accessibilityLabel`, 최소 높이 44.
- 게임 API가 404면 컴포넌트 전체 `null`(지금 동작 유지).
- 스택 헤더가 이미 "놀이터"를 보여주므로 화면 안에 제목을 다시 쓰지 않는다(설계의 "제목 줄"은 칩만 오른쪽 정렬로).

## Review Focus

1. 테마 `cover`가 빈 문자열 → 이미지 대신 `SURFACE` 배경 + 이름만 보여야 한다.
2. 테마 목록 오류(500 등)·빈 목록 → "최애 월드컵" 대체 카드 하나, 누르면 테마 목록 화면.
3. 게스트(`isGuest === true`) → 출석 칩 대신 "로그인하고 도장 받기", 누르면 `goLogin`. `isGuest === null`이면 칩 없음.
4. `streak === 0` → 칩 숨김.
5. 퀴즈 503 → 퀴즈 칸 문구 "잠시 후 다시", 누름 비활성 대신 아무 이동도 하지 않음.

---

### Task 1: PlaygroundGameCards 재작성

**Files:**
- Modify: `src/components/module/PlaygroundGameCards.tsx` (전체)
- Test: `__tests__/playgroundScreen.test.tsx`

**Interfaces:**
- Consumes: `Props { navigation; isGuest: boolean | null; goLogin: () => void }` (그대로), `WorldcupTheme {key, name, cover}`, `QuizToday {correct, finished, streak, ...}`.
- Produces: `export {PlaygroundGameCards}` 이름·Props 그대로 — `PlaygroundScreen`은 수정 없음.

- [ ] **Step 1: 테스트 갱신 (실패 확인용)**

지울 것: `orders the hub sections…`의 섹션 순서 단언, `falls back to the quiz banner…`, `opens the 코노지도 tab…`. `hides the game sections on 404`는 `'오늘 해볼 것'` 대신 `'레버 돌리기'`가 없음을 단언. 새로 넣을 것(접근성 라벨로 찾기, `push`는 render의 `props.navigation.push`를 밖으로 꺼내 단언):

```tsx
it('orders chip, carousel, machine, tiles, community', ...)
// themes [{key:'ballad',name:'발라드 월드컵',cover:'https://x/c.jpg'}], quiz streak 3
// 순서: '출석 3일째' < '발라드' < '레버 돌리기' < '노래 퀴즈' < '내 노래방 카드' < '커뮤니티'
// 글3 있음, 글4 없음, '오늘 해볼 것'·'내 기록'·'코노 지도' 없음
it('opens a worldcup theme from its photo card')
// label '발라드 월드컵 하기' 누름 → push('_PlaygroundWorldcup', {theme:'ballad'})
it('shows a fallback worldcup card when themes fail or are empty')
// getWorldcupThemes reject {response:{status:500}} → '최애 월드컵' 있음; 누르면 push('_PlaygroundWorldcupThemes', undefined)
it('shows the theme name without an image when cover is empty')
// cover:'' → Image 0개, '발라드' 있음
it('opens song pick from the lever')
// label '레버 돌리기' → push('_PlaygroundSongPick', undefined)
it('quiz tile text: progress, finished, 503')
// correct 2 finished false → '오늘 2/5'; finished true → '순위 보기' + 누르면 '_PlaygroundQuizResult'; 503 → '잠시 후 다시', 누르면 push 안 불림
it('guest sees login chip; streak 0 hides chip')
// useGuestLogin 목을 mock 변수로 바꿔 isGuest true → '로그인하고 도장 받기', 누르면 goLogin; isGuest false + streak 0 → '출석' 포함 텍스트 없음
```

- [ ] **Step 2: 실패 확인**

Run: `npx jest __tests__/playgroundScreen.test.tsx`
Expected: 새 테스트들 FAIL (예: '레버 돌리기' 없음).

- [ ] **Step 3: `PlaygroundGameCards` 구현**

구성(위→아래): 칩 줄(오른쪽 정렬) → 가로 `FlatList`(`horizontal`, `snapToInterval = 카드폭+간격`, `decelerationRate="fast"`, 카드폭 `Math.round(useWindowDimensions().width * 0.72)`, 높이 180, `showsHorizontalScrollIndicator={false}`, 카드 라벨 "월드컵" + 이름에서 `/ 월드컵$/` 제거) → 뽑기 머신 카드(둥근 64px 원 안 색 공 4개 View, 문구 "오늘 부를 노래 뽑기" / "나온 곡은 무조건", 버튼 "레버 돌리기") → 두 칸 가로("노래 퀴즈" + 상태 문구, "내 노래방 카드" + "보기"). 캐러셀 로딩 중(`themesQ.isLoading`)은 `SURFACE` 빈 카드 하나. 카드 a11y 라벨: `${name} 하기`(name은 원래 테마 이름), 대체 카드 `최애 월드컵`, 퀴즈 칸 `노래 퀴즈`, 카드 칸 `내 노래방 카드 보기`. 기존 `IconTile`, `TodoRow`, `mainTabNavigations` import는 지운다.

- [ ] **Step 4: 통과 확인**

Run: `npx jest __tests__/playgroundScreen.test.tsx && npx tsc --noEmit && npx eslint src/components/module/PlaygroundGameCards.tsx __tests__/playgroundScreen.test.tsx`
Expected: 모두 PASS, 타입·린트 오류 0.

- [ ] **Step 5: 전체 테스트**

Run: `npx jest`
Expected: 이전과 같은 수의 스위트 PASS(다른 화면 회귀 없음).

- [ ] **Step 6: Commit**

```bash
git add src/components/module/PlaygroundGameCards.tsx __tests__/playgroundScreen.test.tsx
git commit -m "feat(playground): photo carousel + pick machine, drop duplicate rows and kono tile"
```

### Task 2: 시뮬레이터 확인

- [ ] iOS 시뮬레이터에서 놀이터 탭 스크린샷: 다크, 라이트 각 1장. 캐러셀 넘김, 레버 → 뽑기 화면, 사진 카드 → 월드컵 진입 확인. 문제 있으면 Task 1로 돌아가 고친 뒤 테스트 재실행.

# AI 추천 다시 만들기 — 앱 구현 계획 (1.7.0)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** AI 검색 첫 사용 때 음역대·난이도 성향을 한 번 묻고(설정에서 바꾸기), 결과 곡마다 이유 라벨과 목록 위 안내 한 줄을 보인다.

**Architecture:** 레포 `SingSong-Frontend`, `origin/main`에서 새 브랜치 `claude/ai-recommend-app`(worktree `~/Downloads/프로젝트/SingSong-Frontend-wt-ai`). 서버 계획(`SingSong-Backend/docs/superpowers/plans/2026-12-06-ai-recommend-server.md`) Task 6의 API를 쓴다. 서버 API가 배포되기 전에도 앱은 깨지지 않아야 한다(성향 API 404/에러 → 묻지 않고 바로 검색).

**Tech Stack:** React Native 0.88, TypeScript, @tanstack/react-query 5, jest + react-test-renderer.

**Spec:** `SingSong-Backend/docs/superpowers/specs/2026-12-06-ai-recommend-design.md` (9절 앱, 7·8절 API)

## Global Constraints

- 성향 API: `GET /v1/member/preference` → `{data: {vocalRange: "high"|"mid"|"low"|null, preferEasy: boolean|null, answered: boolean}}`, `PUT /v1/member/preference` ← `{vocalRange, preferEasy}` (axiosIns 기준 경로, 앞에 `/api`는 baseURL에 있다).
- AI 응답 곡에 `reasons: string[]`(없을 수 있음), `data.message: string`(빈 문자열 가능).
- 시트 문구(그대로): 제목 "노래 취향을 알려주세요", 음역대 "고음 자신 있어요" / "보통이에요" / "저음이 편해요", 켜고 끄기 "쉬운 곡이 좋아요", 버튼 "저장하고 검색" / "건너뛰기". 설정 항목 이름 "노래 취향".
- 이유 라벨 최대 3개, 기존 디자인 토큰(PR 51·54의 A 깔끔 미니멀, 다크/라이트) 안에서.
- 버전 1.7.0, versionCode 29. 이 계획은 출시하지 않는다(빌드까지).
- 테스트: `npx jest`, `npx tsc --noEmit`.
- 커밋 메시지 끝: 빈 줄 + `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

- 서버가 아직 옛 버전(성향 API 404) — 검색 버튼이 막히지 않고 바로 검색한다. → Task 2 `TestPreferenceGateServerMissing`.
- 사용자가 시트를 뒤로가기·바깥 눌러 닫음 — 건너뛰기와 같게(검색 진행, 다시 안 물음은 저장 성공 때만). → Task 3 `closing the sheet continues search`.
- `reasons`가 없거나 빈 배열인 곡(옛 서버·기타 화면) — SongRow 모양이 지금과 같다. → Task 4 `no reasons renders like before`.
- `message`가 빈 문자열 — 안내 줄을 그리지 않는다. → Task 4 `empty message hides banner`.
- 로그인 안 한 사용자 — AI 화면 진입 조건은 지금과 같고 성향 API를 부르지 않는다. → Task 2 `TestPreferenceGateLoggedOut`.

---

### Task 1: API·타입

**Files:**
- Modify: `src/constants/api.ts` (`API_MEMBER.PREFERENCE: '/v1/member/preference'`)
- Modify: `src/api/member-api.ts` (`getMemberPreference()`, `putMemberPreference(p)`)
- Modify: `src/types/songs.ts` (`Song.reasons?: string[]`, `LlmSongResponse.data.message?: string`), `src/types/userInfo.ts` (`MemberPreference`)
- Test: `__tests__/api-paths.test.ts`

**Interfaces:**
- Produces: `type VocalRange = 'high'|'mid'|'low'`; `interface MemberPreference {vocalRange: VocalRange|null; preferEasy: boolean|null; answered: boolean}`; `getMemberPreference(): Promise<MemberPreference>`; `putMemberPreference(p: {vocalRange: VocalRange|null; preferEasy: boolean|null}): Promise<void>`.

- [ ] **Step 1: 실패 테스트**: `API_MEMBER.PREFERENCE === '/v1/member/preference'`; `putMemberPreference({vocalRange:'high', preferEasy:true})`가 `axiosInstance.put('/v1/member/preference', {vocalRange:'high', preferEasy:true})`를 부른다; `getMemberPreference`가 `res.data.data`를 돌려준다.
- [ ] **Step 2:** `npx jest __tests__/api-paths.test.ts` → FAIL.
- [ ] **Step 3:** 구현(axios mock에 `put` 추가).
- [ ] **Step 4:** 통과, `npx tsc --noEmit`.
- [ ] **Step 5: 커밋** `feat: member preference API and reasons type`

### Task 2: 성향 확인 훅

**Files:**
- Create: `src/hooks/usePreference.ts`, `__tests__/usePreference.test.ts`

**Interfaces:**
- Consumes: Task 1.
- Produces: `usePreference(): {preference: MemberPreference|undefined; shouldAsk: boolean; save: (p) => Promise<void>; skip: () => Promise<void>}` — react-query 키 `['memberPreference']`. `shouldAsk`는 로그인 상태이고 조회가 성공했고 `answered === false`일 때만 true(조회 실패·404·로그아웃이면 false). `skip()`은 `{vocalRange:null, preferEasy:null}` PUT. 저장 실패는 토스트 없이 넘어간다(검색을 막지 않음).
- 로그인 여부는 기존 방식(앱이 AI 화면 진입에 쓰는 것과 같은 저장소)을 따른다.

- [ ] **Step 1: 실패 테스트** (`shouldAsk` 계산을 순수 함수 `decideShouldAsk({loggedIn, status, data})`로 빼서): `TestPreferenceGateServerMissing`(status error → false), `TestPreferenceGateLoggedOut`(false), answered false → true, answered true → false.
- [ ] **Step 2:** FAIL. **Step 3:** 구현. **Step 4:** 통과.
- [ ] **Step 5: 커밋** `feat: usePreference hook`

### Task 3: 성향 시트와 검색 흐름

**Files:**
- Create: `src/components/modal/PreferenceSheet.tsx`, `__tests__/PreferenceSheet.test.tsx`
- Modify: `src/hooks/useAiLlm.ts` (`handleOnPressSearch`), `src/screens/llm/AiLlmScreen.tsx` (시트 렌더)

**Interfaces:**
- Consumes: Task 2 `usePreference`.
- Produces: `PreferenceSheet({visible, initial, onSave(p), onSkip(), onClose()})` — RN `Modal`(아래에서 올라옴, 바깥 누르면 `onClose`). 세 음역대 중 하나 고름(다시 누르면 해제), "쉬운 곡이 좋아요" 스위치, "저장하고 검색"(음역대·쉬움 둘 다 비어도 누를 수 있음 = 건너뛰기와 같은 저장), "건너뛰기".
- 흐름: 검색 버튼 → 문장 비었으면 지금처럼 토스트. `shouldAsk`면 시트를 열고 문장을 기억; 저장·건너뛰기·닫기 뒤 기억한 문장으로 검색을 이어간다. 아니면 바로 검색.

- [ ] **Step 1: 실패 테스트** (react-test-renderer): 문구 7개가 그대로 보인다; "고음 자신 있어요" → "저장하고 검색" → `onSave({vocalRange:'high', preferEasy:false})`; 같은 칩 두 번 → vocalRange null; "건너뛰기" → `onSkip`; `closing the sheet continues search`(useAiLlm 흐름을 작은 함수로 빼서: 닫기 → 검색 함수 1번 호출).
- [ ] **Step 2:** FAIL. **Step 3:** 구현. **Step 4:** 통과.
- [ ] **Step 5: 커밋** `feat: ask vocal range and difficulty once before first AI search`

### Task 4: 결과 화면 — 이유 라벨, 안내 줄

**Files:**
- Modify: `src/components/item/SongRow.tsx` (`reasons?: string[]` prop), `src/screens/llm/AiLlmResult.screen.tsx`, `src/hooks/useAiLlm.ts` (navigate 파라미터에 `resultMessage`), `src/types/navigation.ts`
- Test: `__tests__/SongRow.test.tsx`, `__tests__/AiLlmResult.test.tsx`

**Interfaces:**
- Consumes: Task 1 `Song.reasons`, `LlmSongResponse.data.message`.
- Produces: SongRow는 `reasons`가 1개 이상이면 제목·가수 아래 작은 칩 줄(최대 3개, 넘치면 앞 3개). 결과 화면은 `resultMessage`가 비어 있지 않으면 목록 위 한 줄.

- [ ] **Step 1: 실패 테스트**: 칩 3개 렌더(`testID="reason-chip"` 호스트 노드 3개), 4개 주면 3개; `no reasons renders like before`(reasons 없음/빈 배열 → 칩 0개, 기존 스냅 단언 통과); `empty message hides banner`; message "고음 자신 있음 기준으로 골랐어요"면 그 글이 보인다.
- [ ] **Step 2:** FAIL. **Step 3:** 구현. **Step 4:** 통과.
- [ ] **Step 5: 커밋** `feat: reason chips and message on AI results`

### Task 5: 설정 "노래 취향"

**Files:**
- Modify: `src/screens/home/SettingScreen.tsx`, `src/hooks/useSetting.ts`
- Test: `__tests__/settingPreference.test.tsx`

**Interfaces:**
- Consumes: Task 2 `usePreference`, Task 3 `PreferenceSheet`.
- 로그인 상태일 때만 "노래 취향" 행(기존 행 모양), 오른쪽에 지금 값 요약("고음 · 쉬운 곡" / "보통" / "설정 안 함"). 누르면 같은 시트(버튼 문구 "저장하고 검색" 대신 "저장"), 저장하면 쿼리 무효화.

- [ ] **Step 1: 실패 테스트**: 요약 문자열 함수 `preferenceSummary(p)`: {high,true} → "고음 · 쉬운 곡", {mid,null} → "보통", {null,null} → "설정 안 함", {low,false} → "저음".
- [ ] **Step 2:** FAIL. **Step 3:** 구현(시트에 `saveLabel` prop 추가, 기본 "저장하고 검색"). **Step 4:** 통과.
- [ ] **Step 5: 커밋** `feat: song preference in settings`

### Task 6: 버전·확인

**Files:**
- Modify: `android/app/build.gradle` (versionCode 29, versionName "1.7.0"), `package.json` 그대로.

- [ ] **Step 1:** 버전 올림. `npx jest`, `npx tsc --noEmit` 통과.
- [ ] **Step 2:** 에뮬레이터(Galaxy_S24 AVD)에서 디버그 빌드: 로그인 → AI 검색 → 시트 → 결과 칩·안내 줄, 설정 "노래 취향", 다크/라이트 둘 다. 서버가 새 API를 배포하기 전이면 "시트 없이 바로 검색"만 확인하고, 배포 뒤 다시 본다.
- [ ] **Step 3: 커밋** `chore: 1.7.0`

# 홈 "지금 부를 노래" Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 홈 맨 위에 보관곡·취향 추천으로 채운 "지금 부를 노래"(번호 크게)와 5곡씩 가로로 넘기는 HOT TRENDING을 둔다.

**Architecture:** 서버는 `member_preference.tags`를 저장하고, `airec`에 태그만으로 도는 `RecommendTags`(태그별 후보 → 점수 → 태그 번갈아 고르기 → 무작위 섞기)를 더해 `GET /api/v1/recommend/sing-now`로 낸다. 앱은 보관곡 + sing-now를 합친 가로 카드 모듈, 태그 칩이 붙은 취향 시트, 쪽 단위 HOT TRENDING을 만든다.

**Tech Stack:** Go 1.26 / Gin / PostgreSQL(pgvector) / testify, React Native 0.88 / TypeScript / tanstack-query / twrnc / jest.

**Spec:** `docs/superpowers/specs/2026-12-14-home-sing-now-design.md`

## Global Constraints

- 태그는 `airec.TagLabel`의 키 20개만, 최대 3개, 중복 제거. 그 밖이면 400.
- PUT preference에 `tags`가 없으면(필드 자체가 없으면) 기존 태그를 그대로 둔다.
- 추천은 최대 20곡. 고른 태그가 모두 보이게 태그별로 번갈아 넣는다. 같은 태그여도 열 때마다 조금 달라진다.
- 카드에서 TJ 번호가 가장 큰 글자.
- 추천 API가 느리거나 실패해도 홈은 뜬다(모듈만 숨김).
- 새 의존성 없음(서버·앱). 공개 레포: 비밀값·운영 데이터 없음.
- 운영 DB 쓰기(추가 SQL)는 사용자가 이미지 배포 전에 한다.
- 앱 작업은 SingSong-Frontend `origin/main`에서 새 브랜치, 첫 iOS 출시(#58)에는 싣지 않는다.
- 화면 글은 한국어, 색은 `designatedColor` 이름만.

## Review Focus

1. 옛 앱이 `{"vocalRange":"high","preferEasy":true}`만 PUT → 저장된 태그가 지워지면 안 된다. (Task 1 테스트)
2. 곡이 적은 태그(예: 캐롤 5곡) + 많은 태그(발라드 30곡) → 캐롤 5곡이 전부 들어가고 나머지를 발라드가 채운다, 에러 없음. (Task 2 테스트)
3. 취향 줄이 아예 없는 회원 → sing-now가 500이 아니라 `needsTaste: true`, 빈 목록. (Task 3 테스트)
4. 게스트(성별 Unknown, 출생연도 0) → sing-now가 정상 동작. (Task 3 테스트)
5. sing-now 실패 → 홈의 다른 모듈은 그대로, "지금 부를 노래"만 숨김(보관곡이 있으면 보관곡만). (Task 6 테스트)

---

## 서버 (SingSong-Backend, 이 worktree, 브랜치 `claude/home-sing-now`)

테스트: `go test -p 1 ./...`(병렬이면 같은 테스트 DB를 지워 실패). 테스트 DB는 `pkg.NewTestPG`가 `schema.sql`로 만든다.

### Task 1: 취향에 태그 저장

**Files:**
- Modify: `schema.sql` (member_preference), `internal/airec/recommend.go` (`Pref` 사용처 `LoadPref`), `internal/airec/score.go:27` (`Pref`), `internal/handler/memberPreference.go`
- Create: `docs/sql/2026-12-14-preference-tags.sql`
- Test: `internal/handler/memberPreference_test.go`

**Interfaces:**
- Produces: `airec.Pref{VocalRange string; PreferEasy *bool; Tags []string}`; `LoadPref`가 `Tags`도 채운다(없으면 nil). 응답 `MemberPreferenceResponse.Tags []string \`json:"tags"\``(없으면 `[]`). 요청 `MemberPreferenceRequest.Tags *[]string \`json:"tags"\``(nil = 안 보냄).

- [ ] **Step 1: 실패 테스트**

```go
func TestPreferenceTags(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	code, _ := callPref(t, PutMemberPreference(db), id, "PUT", `{"vocalRange":"high","preferEasy":true,"tags":["ballads","carol","ballads"]}`)
	assert.Equal(t, http.StatusOK, code)
	_, d := callPref(t, GetMemberPreference(db), id, "GET", "")
	assert.Equal(t, []any{"ballads", "carol"}, d["tags"])
	// 옛 앱: tags 없이 음역만 → 태그 유지 (Review Focus 1)
	callPref(t, PutMemberPreference(db), id, "PUT", `{"vocalRange":"low","preferEasy":null}`)
	_, d = callPref(t, GetMemberPreference(db), id, "GET", "")
	assert.Equal(t, []any{"ballads", "carol"}, d["tags"])
	assert.Equal(t, "low", d["vocalRange"])
	// 빈 배열은 지움
	callPref(t, PutMemberPreference(db), id, "PUT", `{"vocalRange":null,"preferEasy":null,"tags":[]}`)
	_, d = callPref(t, GetMemberPreference(db), id, "GET", "")
	assert.Equal(t, []any{}, d["tags"])
}

func TestPreferenceTagsRejected(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addTestMember(t, db)
	for _, body := range []string{`{"tags":["ballads","carol","duet","rnb"]}`, `{"tags":["nope"]}`} {
		code, _ := callPref(t, PutMemberPreference(db), id, "PUT", body)
		assert.Equal(t, http.StatusBadRequest, code, body)
	}
}
```
기존 `TestPreferenceRoundTrip`의 기대 map에 `"tags": []any{}`를 더한다.

- [ ] **Step 2: 실패 확인** — `go test -p 1 ./internal/handler -run TestPreference -v` → FAIL(`tags` 없음).

- [ ] **Step 3: 구현**
  - `schema.sql`의 member_preference에 `tags text[]` 열.
  - `docs/sql/2026-12-14-preference-tags.sql`: 머리 주석(운영은 이미지 배포 전에 사용자가 실행, 두 번 돌려도 안전) + `set role singsong;` + `alter table member_preference add column if not exists tags text[];` + `reset role;` (2026-12-06 운영 SQL처럼 표 변경은 singsong 역할).
  - `LoadPref`: `select vocal_range, prefer_easy, tags` — `pgtype`/`pq.Array` 중 이미 go.mod에 있는 것으로 스캔(새 의존성 금지).
  - PUT: 태그 검증(TagLabel 키, 중복 제거 후 최대 3개). `Tags == nil`이면 upsert에서 tags를 건드리지 않는다(`tags = coalesce($4, member_preference.tags)` 꼴, insert는 `$4`가 null이면 null). `[]`는 빈 배열로 저장.
  - GET/PUT 응답에 `tags`(nil이면 `[]`). PUT 응답은 저장 뒤 값을 다시 읽어 돌려준다. swagger 주석에 tags 설명 한 줄.

- [ ] **Step 4: 통과 확인** — `go test -p 1 ./internal/handler -run TestPreference -v` → PASS, `go test -p 1 ./internal/airec` → PASS.

- [ ] **Step 5: 커밋** — `git commit -m "feat(preference): save up to 3 taste tags"`

### Task 2: `airec.RecommendTags`

**Files:**
- Modify: `internal/airec/recommend.go` (뒷부분을 함수로 빼기), `internal/airec/candidates.go` (태그 하나용 후보)
- Test: `internal/airec/recommend_test.go`

**Interfaces:**
- Consumes: `Pref.Tags`(Task 1).
- Produces: `func RecommendTags(ctx context.Context, d Deps, u User, tags []string) (Result, error)` — `Result.Songs`는 최대 20곡, 각 `Scored.Reasons`에 태그 이유가 들어간다. `d.Rand`가 nil이면 섞지 않는다(테스트 고정용).

- [ ] **Step 1: 실패 테스트** (기존 `addSong`/`tsong`에 태그를 넣을 수 있게 `tsong`에 `tags []string`을 더하고 insert에서 해당 bool 열을 true로)

```go
func TestRecommendTagsKeepsEveryTag(t *testing.T) { // Review Focus 2
	db := pkg.NewTestPG(t)
	for i := 1; i <= 30; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("발라드%d", i), artist: fmt.Sprintf("가수%d", i), tj: float64(100 + i), tags: []string{"ballads"}})
	}
	for i := 1; i <= 5; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("캐롤%d", i), artist: fmt.Sprintf("캐롤가수%d", i), tj: float64(i), tags: []string{"carol"}})
	}
	res, err := RecommendTags(context.Background(), deps(db, nil), User{}, []string{"ballads", "carol"})
	require.NoError(t, err)
	carols := 0
	for _, s := range res.Songs {
		if strings.HasPrefix(s.Title, "캐롤") { carols++ }
	}
	assert.Len(t, res.Songs, 20)
	assert.Equal(t, 5, carols)
}

func TestRecommendTagsVariesWithRand(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 1; i <= 80; i++ {
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), tj: 10, tags: []string{"ballads"}})
	}
	pick := func(seed int64) []string {
		d := deps(db, nil); d.Rand = rand.New(rand.NewSource(seed))
		res, err := RecommendTags(context.Background(), d, User{}, []string{"ballads"})
		require.NoError(t, err)
		var out []string
		for _, s := range res.Songs { out = append(out, s.Title) }
		return out
	}
	assert.NotEqual(t, pick(1), pick(2))
}

func TestRecommendTagsUsesVocalPref(t *testing.T) — 회원 pref vocal_range='high' 저장, high 곡 하나(tj 낮음)가 high 아닌 같은 점수대 곡보다 앞(첫 5곡 안)에 온다.
```
`deps(db, nil)`이 nil Gemini를 받는지 확인하고, 안 되면 Gemini 없는 Deps를 만드는 작은 도우미를 테스트에 둔다.

- [ ] **Step 2: 실패 확인** — `go test -p 1 ./internal/airec -run RecommendTags -v` → FAIL(undefined).

- [ ] **Step 3: 구현**
  - `Recommend`의 "후보 모은 뒤" 부분(`personalVector` → `enrich` → `LoadPref` → `ScoreAll` → `Select`)을 `func rankPool(ctx, d, u, q Query, p pool, n int, artists []string) ([]Scored, Pref, int, error)` 같은 함수로 빼서 두 곳이 같이 쓴다. `Recommend` 동작·테스트는 그대로.
  - `RecommendTags`: 태그마다 `Query{Tags: []string{tag}, Popular: true}`로 `addConditionCandidates`(기존 함수) → `rankPool`로 그 태그 후보를 점수순 최대 60개(`Select(..., 60, d.Rand, nil)`) → 태그 목록을 돌며 하나씩 번갈아 넣되 이미 넣은 곡(`dedupeKey`)·같은 가수 3곡 넘김은 건너뜀 → 20곡에서 멈춤. 한 태그 후보가 떨어지면 남은 태그로 채운다.
  - 빈 `tags`면 `Result{}`, nil 에러.

- [ ] **Step 4: 통과 확인** — `go test -p 1 ./internal/airec -v` → 기존 + 새 테스트 PASS.

- [ ] **Step 5: 커밋** — `git commit -m "feat(airec): RecommendTags mixes every chosen tag"`

### Task 3: `GET /api/v1/recommend/sing-now`

**Files:**
- Create: `internal/handler/singNow.go`, `internal/handler/singNow_test.go`
- Modify: `router/router.go:95-100` (recommend 그룹), `router/router_smoke_test.go`

**Interfaces:**
- Consumes: `airec.LoadPref`(Task 1), `airec.RecommendTags`(Task 2), 기존 `fillAiSongs(ctx, db, memberId, ranked) ([]AiSongResponse, error)`.
- Produces: 응답 `data`: `SingNowResponse{Songs []AiSongResponse \`json:"songs"\`; NeedsTaste bool \`json:"needsTaste"\`}`. 각 곡은 `fillAiSongs`가 주는 필드(songNumber, songName, singerName, album, isKeep, reasons …).

- [ ] **Step 1: 실패 테스트**

```go
func TestSingNowNeedsTaste(t *testing.T)    // 취향 줄 없음 → 200, needsTaste true, songs [] (Review Focus 3)
func TestSingNowReturnsSongs(t *testing.T)  // tags ['ballads'] 저장, 발라드 25곡 → 200, needsTaste false, songs 20개, 첫 곡 songNumber > 0, reasons 비지 않음
func TestSingNowGuest(t *testing.T)         // c.Set("gender","Unknown"), c.Set("birthYear",0) → 200 (Review Focus 4)
```
`c.Set("memberId", id)`, `gender`, `birthYear`는 AI 검색 핸들러 테스트와 같은 방식으로 넣는다.

- [ ] **Step 2: 실패 확인** — `go test -p 1 ./internal/handler -run SingNow -v` → FAIL.

- [ ] **Step 3: 구현** `func SingNow(db *sql.DB, deps airec.Deps) gin.HandlerFunc` — memberId·gender·birthYear는 `FunctionCallingWithTypesRecommedation`과 같은 방식으로 꺼낸다. `LoadPref` → 태그 없으면 `needsTaste`. 있으면 요청마다 `d.Rand = rand.New(rand.NewSource(time.Now().UnixNano()))`(공유 금지) 후 `RecommendTags` → `fillAiSongs`. swagger 주석. 라우터: `recommend.GET("/sing-now", middleware.AuthMiddleware(db), handler.SingNow(db, aiDeps))`. smoke 테스트 표에 `{method: "GET", path: "/api/v1/recommend/sing-now"}` 추가(기존 행 모양 따라).

- [ ] **Step 4: 통과 확인** — `go test -p 1 ./...` → 전체 PASS, `go vet ./...` 깨끗.

- [ ] **Step 5: 커밋** — `git commit -m "feat: GET /api/v1/recommend/sing-now"`

---

## 앱 (SingSong-Frontend, 새 worktree `~/Downloads/singsong-home` ← `origin/main`, 브랜치 `claude/home-sing-now`)

ASCII 경로에 만든다(`프로젝트` 경로는 pod install이 깨짐). `.env`는 `~/Downloads/singsong-ios/.env`를 복사(gitignore됨). 확인: `npx tsc --noEmit`, `npx jest`, `npx eslint src __tests__`.

### Task 4: API와 타입

**Files:**
- Modify: `src/types/userInfo.ts` (`MemberPreference`), `src/api/member-api.ts:93-110`, `src/constants/api.ts`, 곡 추천 API 파일(`src/api/` 안 AI 추천 호출이 있는 파일)
- Test: `__tests__/api-paths.test.ts`

**Interfaces:**
- Produces: `MemberPreference.tags: string[]`; `putMemberPreference(p: {vocalRange; preferEasy; tags?: string[]})`; `getSingNow(): Promise<{songs: Song[]; needsTaste: boolean}>`(`Song`은 `src/types/songs.ts`의 기존 타입, `reasons?: string[]` 있음); `API_SONG`에 `SING_NOW: 'v1/recommend/sing-now'`.

- [ ] **Step 1: 실패 테스트** — api-paths 테스트에 `SING_NOW` 경로가 `v1/recommend/sing-now`인지 한 줄.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/api-paths.test.ts` → FAIL.
- [ ] **Step 3: 구현** — 위 시그니처대로. `tags`를 안 넘기면 요청 본문에서 빠지게(옛 동작 유지).
- [ ] **Step 4: 통과 확인** — `npx jest __tests__/api-paths.test.ts && npx tsc --noEmit` → PASS.
- [ ] **Step 5: 커밋** — `git commit -m "feat(api): taste tags and sing-now"`

### Task 5: 취향 시트에 태그 칩

**Files:**
- Modify: `src/components/message/PreferenceSheet.tsx`, `src/hooks/usePreference.ts`, `src/screens/llm/AiLlmScreen.tsx`·`src/screens/home/SettingScreen.tsx`(onSave에 tags 전달)
- Test: `__tests__/PreferenceSheet.test.tsx`

**Interfaces:**
- Consumes: `putMemberPreference(..., tags)`(Task 4), 태그 목록 `airec.TagLabel`의 키·한글 이름 — 앱에 상수 `TASTE_TAGS: {key: string; label: string}[]` 20개를 둔다(서버 `TagLabel`과 같은 키·이름: breakup 이별, ballads 발라드, ssum 썸, carol 캐롤, duet 듀엣, rainy 비 오는 날, wedding 축가, military 군대, office 회식, finale 마무리, classics 명곡, dance 신나는, high 고음, low 저음, rnb 알앤비, pop 팝, hiphop 힙합, jpop J-POP, musical 뮤지컬, band 밴드).
- Produces: `PreferenceSheet` props에 `initialTags?: string[]`, `showTags?: boolean`; `onSave({vocalRange, preferEasy, tags})`.

- [ ] **Step 1: 실패 테스트**

```tsx
test('최대 3개 태그만 고르고 저장에 넘긴다', () => {
  const onSave = jest.fn();
  const {getByText} = render(<PreferenceSheet visible showTags onSave={onSave} onClose={() => {}} />);
  ['발라드', '이별', '캐롤', '듀엣'].forEach(l => fireEvent.press(getByText(l)));
  fireEvent.press(getByText('저장'));
  expect(onSave).toHaveBeenCalledWith(expect.objectContaining({tags: ['ballads', 'breakup', 'carol']}));
});
```
(실제 버튼 글·필수 props는 기존 테스트 파일에 맞춘다.)

- [ ] **Step 2: 실패 확인** — `npx jest __tests__/PreferenceSheet.test.tsx` → FAIL.
- [ ] **Step 3: 구현** — 칩 20개(줄바꿈 배치), 고른 칩 강조, 4번째는 무시. `usePreference`의 저장이 tags를 넘기고 저장 뒤 `['memberPreference']`와 `['singNow']` 쿼리를 무효화.
- [ ] **Step 4: 통과 확인** — `npx jest && npx tsc --noEmit` → PASS.
- [ ] **Step 5: 커밋** — `git commit -m "feat: pick up to 3 taste tags"`

### Task 6: "지금 부를 노래" 모듈과 홈 순서

**Files:**
- Create: `src/components/module/SingNowModule.tsx`, `src/components/card/SingNowCard.tsx`, `src/utils/singNow.ts`
- Modify: `src/screens/home/HomeScreen.tsx:398-445`, `src/components/index.ts`
- Test: `__tests__/singNow.test.tsx`

**Interfaces:**
- Consumes: `getRecentKeep(size)`(기존), `getSingNow()`(Task 4), `PreferenceSheet`(Task 5).
- Produces: `mergeSingNow(keeps: Song[], recs: Song[]): SingNowItem[]` — 보관곡 먼저, 같은 `songId`는 한 번, 최대 30개. `SingNowItem = {songId; songNumber; songName; singerName; album; reason?: string; kept: boolean}`.

- [ ] **Step 1: 실패 테스트**

```ts
test('보관곡이 먼저, 같은 곡은 한 번', () => {
  const out = mergeSingNow([keep(1), keep(2)], [rec(2, '발라드라서'), rec(3, '이별 노래')]);
  expect(out.map(x => x.songId)).toEqual([1, 2, 3]);
  expect(out[1].kept).toBe(true);
  expect(out[2].reason).toBe('이별 노래');
});
test('추천이 실패하면 보관곡만, 보관곡도 없으면 모듈을 그리지 않는다', ...); // Review Focus 5: getSingNow를 reject로 모킹, SingNowModule 렌더 → 보관곡 카드만 / 둘 다 없으면 null
test('needsTaste면 취향 고르기 카드가 맨 앞', ...);
test('카드에서 번호 글자가 제목보다 크다', ...); // SingNowCard 렌더, 번호 Text의 fontSize > 제목 fontSize
```
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/singNow.test.tsx` → FAIL.
- [ ] **Step 3: 구현**
  - `SingNowModule`: `useQuery(['recentKeep'])` + `useQuery(['singNow'], getSingNow)`; 가로 `FlatList`; 불러오는 중 회색 카드 3개; 머리글 "지금 부를 노래" + 오른쪽 "취향 바꾸기"(시트 열기). 카드 누르면 기존 곡 상세 이동(홈의 다른 카드와 같은 navigate).
  - `SingNowCard`: 번호(가장 큰 글자) · 제목 · 가수 · 이유 한 줄(없으면 보관곡은 "보관한 곡").
  - 홈 순서: `HomeSearchBar` → `SingNowModule` → `HotTrendingModule` → 나머지 기존 순서(`LatestCommentModule`, `TaglistModule`, …). `RecentKeepModule`은 홈에서 뺀다(컴포넌트 파일은 다른 곳에서 쓰면 둔다).
- [ ] **Step 4: 통과 확인** — `npx jest && npx tsc --noEmit && npx eslint src __tests__` → PASS.
- [ ] **Step 5: 커밋** — `git commit -m "feat(home): sing-now module at the top"`

### Task 7: HOT TRENDING 5곡씩 가로로

**Files:**
- Modify: `src/components/list/HotTrendingV2.tsx`, `src/utils/chart.ts`
- Test: `__tests__/chart.test.ts`

**Interfaces:**
- Produces: `chunkSongs<T>(songs: T[], size: number): T[][]` in `src/utils/chart.ts`.

- [ ] **Step 1: 실패 테스트** — `expect(chunkSongs([1..10], 5)).toEqual([[1..5],[6..10]])`, 7곡이면 `[[5],[2]]`, 빈 배열이면 `[]`.
- [ ] **Step 2: 실패 확인** — `npx jest __tests__/chart.test.ts` → FAIL.
- [ ] **Step 3: 구현** — 상위 10곡(`firstSongs` 기존)을 `chunkSongs(…, 5)`로 나눠 가로 `FlatList`(`pagingEnabled` 대신 `snapToInterval` = 화면 폭의 90% + 간격, `decelerationRate="fast"`), 각 쪽은 기존 `HotTrendingItem` 5줄. 아래에 쪽 점 2개.
- [ ] **Step 4: 통과 확인** — `npx jest && npx tsc --noEmit` → PASS.
- [ ] **Step 5: 커밋** — `git commit -m "feat(home): HOT TRENDING swipes 5 at a time"`

### Task 8: 시뮬레이터 확인

- [ ] 로컬 서버(이 브랜치, 테스트 DB 아님 — `docker` singsong-pgvector에 schema.sql + 샘플 곡)로 앱 HOST를 돌려 iOS 시뮬레이터(iPhone 17 Pro)에서: 홈 맨 위 검색창 → "지금 부를 노래"(취향 고르기 카드) → 태그 3개 저장 → 카드가 채워짐, 번호가 크게 → HOT TRENDING 두 쪽 스와이프. 다크/라이트 둘 다 스크린샷.
- [ ] 운영 서버에 아직 sing-now가 없을 때(404) 홈이 깨지지 않는지(모듈 숨김) 확인.

---

## 배포 순서(머지는 사용자가 "머지해"라고 할 때만)

1. 사용자가 운영에 `docs/sql/2026-12-14-preference-tags.sql` 실행.
2. 서버 PR 머지 → 이미지 → my-k8s에 schema 사본·서버 태그 PR.
3. 앱 PR은 다음 업데이트(안드로이드·iOS)로.

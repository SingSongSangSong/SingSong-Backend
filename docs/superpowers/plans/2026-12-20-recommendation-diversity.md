# 추천 다양성(인기는 문턱으로만) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 노래 뽑기·보관함 기반 추천·장르별 AI 추천이 멜론 좋아요 1만 이상 곡 안에서 무작위로 넓게 고르게 한다.

**Architecture:** 걸러내기 대신 "아는 곡 먼저" 두 군데로 끝낸다. (1) 후보 SQL은 `아는 곡 먼저 → 그 안은 random() → 나머지는 예전 인기 순`으로 정렬해 모자라면 자연히 덜 유명한 곡으로 채운다. (2) `ScoreAll`은 문턱 미만 곡 점수에서 1을 빼서, 아는 곡이 다 떨어진 뒤에만 나오게 한다. 테스트 곡은 `melon_likes`가 NULL이라 모두 "모르는 곡"으로 같게 취급되어 기존 순서 테스트가 그대로 통과한다.

**Tech Stack:** Go/gin, PostgreSQL + pgvector, testify.

**Spec:** `docs/superpowers/specs/2026-12-20-recommendation-diversity-design.md`

## Global Constraints

- 문턱: 멜론 좋아요 `10000` 이상. 상수 `airec.KnownMinLikes` 하나에만 적는다.
- 응답 모양(JSON 필드)은 바꾸지 않는다. 앱 변경 없음.
- 인기차트, `popular-sung`, 퀴즈·월드컵(`internal/game`)은 건드리지 않는다.
- 기본 인기 비중 `0.3 → 0.1`. `q.Popular`(사용자가 "인기"라고 말함)일 때만 기존 `0.35/0.45` 유지.
- `Select` 섞는 폭 `0.02 → 0.05`.
- 테스트: `TEST_DATABASE_URL`은 로컬 docker `singsong-pgvector`(55435)의 전용 DB `reco_diversity_test`, `TEST_REDIS_ADDR`는 이 작업용으로 새로 띄운 컨테이너만(`singsong-redis` 56379 금지 — `NewTestRedis`가 FLUSH함). 실행은 `go test -p 1 ./...`.

## Review Focus

1. 아는 곡이 적은 장르(J-POP·트로트) — 목록이 비지 않고 덜 유명한 곡으로 채워져야 한다. 기존 테스트 곡이 모두 likes NULL이라 기존 `TestRecommendTags*`·`TestPick*`가 이 경우를 덮는다(Task 1·3에서 그대로 통과해야 함).
2. 가수를 콕 집은 검색(`q.Artists`) — 그 가수의 덜 유명한 곡이 벌점을 받으면 안 된다 → Task 1 `TestScoreNamedArtistNotPenalized`.
3. 보관함 기반에서 임베딩 이웃이 전부 덜 유명한 곡 — 조건 채우기로 아는 곡이 들어와야 한다 → Task 2 `TestSimilarToSetPrefersKnownFill`.
4. 노래 뽑기에서 TJ 점수가 높은 덜 유명한 곡이 아는 곡보다 앞에 오면 안 된다 → Task 3 `TestPickKnownFirst`.
5. 운영 규모에서 `random()` 정렬이 느려짐 → Task 4 Step 2에서 복제본 `EXPLAIN ANALYZE`.

---

### Task 1: 점수 — 문턱 벌점, 인기 비중, 섞는 폭

**Files:**
- Modify: `internal/airec/score.go` (`ScoreAll`, `Select`)
- Modify: `internal/airec/recommend.go:195` (`RecommendTags`의 `Popular: true` 제거)
- Test: `internal/airec/score_test.go`

**Interfaces:**
- Note: 벌점 예외는 `q.Artists`(가수를 콕 집은 검색)뿐이다. 씨앗 곡 자체는 원래 결과에서 빠지므로 따로 예외가 필요 없다.
- Produces: `const KnownMinLikes = 10000` (package `airec`, `score.go`), `func Known(c Candidate) bool` — `c.MelonLikes >= KnownMinLikes`.

- [ ] **Step 1: 실패하는 테스트 작성** (`score_test.go`)

```go
func TestScoreUnknownBelowKnown(t *testing.T) {
	known := Candidate{Title: "a", Artist: "x", Sim: 0, SeedSim: -1, PersonalSim: -1, MelonLikes: 10000}
	unknown := Candidate{Title: "b", Artist: "y", Sim: 1, SeedSim: -1, PersonalSim: -1, MelonLikes: 9999, TJ: 100}
	s := ScoreAll(Query{}, Pref{}, []Candidate{known, unknown})
	assert.Greater(t, s[0].Score, s[1].Score) // a perfect match under the threshold still ranks below any known song
}

func TestScoreNamedArtistNotPenalized(t *testing.T) {
	c := Candidate{Title: "b", Artist: "y", Sim: 1, SeedSim: -1, PersonalSim: -1, MelonLikes: 0}
	plain := ScoreAll(Query{}, Pref{}, []Candidate{c})[0].Score
	named := ScoreAll(Query{Artists: []string{"y"}}, Pref{}, []Candidate{c})[0].Score
	assert.InDelta(t, 1.0, named-plain, 1e-9)
}

func TestScoreLowPopularityWeight(t *testing.T) {
	// default: popularity is only a tie-breaker (0.1); a 0.25 match gap beats full popularity
	a := Candidate{Title: "a", Sim: 0.75, SeedSim: -1, PersonalSim: -1, MelonLikes: 10000}
	b := Candidate{Title: "b", Sim: 0.5, SeedSim: -1, PersonalSim: -1, MelonLikes: 1e6, TJ: 1, Actions: 1, GroupActions: 1}
	s := ScoreAll(Query{}, Pref{}, []Candidate{a, b})
	assert.Greater(t, s[0].Score, s[1].Score)
}

func TestSelectShufflesWithinPointZeroFive(t *testing.T) {
	in := []Scored{scored("a", "1", 0.90), scored("b", "2", 0.86), scored("c", "3", 0.50)}
	firsts := map[string]bool{}
	for seed := int64(0); seed < 50; seed++ {
		out := Select(in, 3, rand.New(rand.NewSource(seed)), nil)
		firsts[out[0].Title] = true
		assert.Equal(t, "c", out[2].Title)
	}
	assert.True(t, firsts["a"] && firsts["b"], "0.04 apart must shuffle")
}
```

- [ ] **Step 2: 실패 확인**

Run: `go test ./internal/airec -run 'TestScoreUnknownBelowKnown|TestScoreNamedArtistNotPenalized|TestScoreLowPopularityWeight|TestSelectShufflesWithinPointZeroFive' -v`
Expected: FAIL (네 테스트 모두 점수·순서 assert 실패)

- [ ] **Step 3: 구현**
  - `score.go`: `KnownMinLikes`, `Known` 추가. `ScoreAll`에서 기본 `wMatch, wPop := 0.5, 0.1`(Popular면 기존 0.35, 0.45). `!Known(c) && !slices.Contains(q.Artists, c.Artist)`이면 점수에서 `1`을 뺀다(한 줄 주석: 아는 곡이 다 떨어진 뒤에만 채움용으로 나오게).
  - `Select`: `0.02` → `0.05`.
  - `recommend.go` `RecommendTags`: `Query{Tags: ..., SingGender: ...}`에서 `Popular: true` 삭제.

- [ ] **Step 4: 통과 + 기존 airec 테스트 확인**

Run: `TEST_DATABASE_URL=… TEST_REDIS_ADDR=… go test -p 1 ./internal/airec`
Expected: PASS. 기존 테스트가 깨지면 기대값이 옛 가중치(0.3)·섞는 폭(0.02)에 묶인 것인지 보고, 그 경우만 기대값을 새 규칙에 맞게 고친다(다른 이유면 구현을 고친다).

- [ ] **Step 5: 커밋**

```bash
git add internal/airec/score.go internal/airec/score_test.go internal/airec/recommend.go
git commit -m "feat(airec): 멜론 좋아요 1만 미만은 채움용, 인기 비중 0.1, 섞는 폭 0.05"
```

---

### Task 2: 후보 — 아는 곡 먼저 무작위, 보관함 채우기, 임베딩 순서

**Files:**
- Modify: `internal/airec/candidates.go:116-117` (`conditionQuery` order by)
- Modify: `internal/airec/similar.go` (`SimilarToSet` 루프의 `len(out) >= n` 판정)
- Modify: `internal/airec/embed.go:76` (`pendingSongs` order by)
- Test: `internal/airec/recommend_test.go`(`tsong`에 `likes int` 필드, `addSong` insert에 `melon_likes` 추가), `internal/airec/similar_test.go`, `internal/airec/embed_test.go`

**Interfaces:**
- Consumes: `KnownMinLikes`, `Known(c Candidate) bool` (Task 1)
- Produces: `var KnownFirst string` (package `airec`) — SQL order-by 조각 `coalesce(melon_likes,0) >= 10000 desc, case when coalesce(melon_likes,0) >= 10000 then random() end` (숫자는 `KnownMinLikes`로 만든다; 컬럼은 별칭 없이 `melon_likes` — `song_info`만 이 컬럼을 가진 쿼리에서 쓴다). Task 3이 쓴다.

- [ ] **Step 1: 실패하는 테스트 작성**

```go
// recommend_test.go
func TestRecommendTagsDrawsFromKnownSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 400; i++ { // more known songs than condLimit (300): the pool must be a random draw, not the top 300 by TJ
		addSong(t, db, tsong{name: fmt.Sprintf("곡%d", i), artist: fmt.Sprintf("가수%d", i), tj: float64(i), likes: 20000, tags: []string{"ballads"}})
	}
	addSong(t, db, tsong{name: "덜유명", artist: "덜유명가수", tj: 1000, likes: 10, tags: []string{"ballads"}})
	seen := map[string]bool{}
	for seed := int64(0); seed < 5; seed++ {
		res, err := RecommendTags(context.Background(), deps(db, rand.New(rand.NewSource(seed))), User{}, []string{"ballads"})
		require.NoError(t, err)
		for _, s := range res.Songs {
			assert.NotEqual(t, "덜유명", s.Title)
			seen[s.Title] = true
		}
	}
	low := 0
	for i := 0; i < 100; i++ { // the 100 lowest-TJ known songs were never reachable before
		if seen[fmt.Sprintf("곡%d", i)] {
			low++
		}
	}
	assert.Greater(t, low, 0)
}

// similar_test.go
func TestSimilarToSetPrefersKnownFill(t *testing.T) {
	db := pkg.NewTestPG(t)
	s1 := addSong(t, db, tsong{name: "씨앗", artist: "씨앗가수", tj: 1, genre: "발라드", likes: 50000})
	addEmb(t, db, s1, axisVec(1, 2, 0))
	for i := 0; i < 15; i++ { // embedded neighbours, all under the threshold
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("이웃%d", i), artist: fmt.Sprintf("이웃가수%d", i), tj: 1, genre: "발라드"}), axisVec(1, 2, 0.1))
	}
	for i := 0; i < 15; i++ { // known songs of the seed's genre, no embedding
		addSong(t, db, tsong{name: fmt.Sprintf("아는곡%d", i), artist: fmt.Sprintf("아는가수%d", i), tj: 1, genre: "발라드", likes: 20000})
	}
	got, err := SimilarToSet(context.Background(), deps(db, nil), User{}, []int64{s1}, nil, 10)
	require.NoError(t, err)
	require.Len(t, got, 10)
	for _, s := range got {
		assert.True(t, Known(s.Candidate), s.Title)
	}
}

// embed_test.go
func TestPendingSongsKnownFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	hot := addSong(t, db, tsong{name: "인기", artist: "a", tj: 100})
	known := addSong(t, db, tsong{name: "아는곡", artist: "b", tj: 1, likes: 10000})
	jobs, err := pendingSongs(context.Background(), db)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	assert.Equal(t, []int64{known, hot}, []int64{jobs[0].id, jobs[1].id})
}
```

- [ ] **Step 2: 실패 확인**

Run: `TEST_DATABASE_URL=… TEST_REDIS_ADDR=… go test -p 1 ./internal/airec -run 'TestRecommendTagsDrawsFromKnownSongs|TestSimilarToSetPrefersKnownFill|TestPendingSongsKnownFirst' -v`
Expected: FAIL (세 테스트 모두 assert 실패)

- [ ] **Step 3: 구현**
  - `candidates.go`: `KnownFirst` 정의. `conditionQuery`의 order by를 `<matched> KnownFirst, coalesce(s.tj_score,0) + s.popularity desc, coalesce(s.melon_likes,0) desc`로.
  - `similar.go`: 반환 판정 `len(out) >= n`을 "`out` 중 `Known`인 곡 수 ≥ n"으로 바꿔, 이웃이 덜 유명한 곡뿐이면 다음 `fills` 조건 후보를 더 넣게 한다. `i == len(fills)`이면 지금처럼 있는 대로 반환(모자라면 덜 유명한 곡으로 채움).
  - `embed.go` `pendingSongs`: order by 맨 앞에 `(coalesce(s.melon_likes,0) >= KnownMinLikes) desc,` (무작위 아님).

- [ ] **Step 4: 통과 + airec 전체**

Run: `TEST_DATABASE_URL=… TEST_REDIS_ADDR=… go test -p 1 ./internal/airec`
Expected: PASS

- [ ] **Step 5: 커밋**

```bash
git add internal/airec/candidates.go internal/airec/similar.go internal/airec/embed.go internal/airec/*_test.go
git commit -m "feat(airec): 조건 후보는 아는 곡 먼저 무작위, 보관함 추천은 아는 곡으로 채움, 임베딩은 아는 곡 먼저"
```

---

### Task 3: 노래 뽑기 — 아는 곡 중 무작위 100곡

**Files:**
- Modify: `internal/handler/pick.go:71` (order by), godoc `@Description` 문구("인기곡 상위 100곡을 인기 순으로" → "멜론 좋아요 1만 이상 곡 중 무작위 100곡, 모자라면 인기 순으로 채움")
- Test: `internal/handler/pick_test.go`

**Interfaces:**
- Consumes: `airec.KnownFirst` (Task 2)

- [ ] **Step 1: 실패하는 테스트 작성**

```go
func TestPickKnownFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	known := map[int64]bool{}
	for i := 0; i < 30; i++ {
		known[addPickSong(t, db, "발라드", "여성", 0, 0, 10000)] = true
	}
	for i := 0; i < 30; i++ {
		addPickSong(t, db, "발라드", "여성", 100, 1, 9999) // higher TJ, under the threshold
	}
	code, list := callPick(t, db, 0, "genre=ballad&gender=female")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, list, 60)
	for i, id := range pickIDs(list) {
		assert.Equal(t, i < 30, known[id], "rank %d", i+1)
	}
}

func TestPickKnownOrderVaries(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 150; i++ {
		addPickSong(t, db, "발라드", "여성", float64(i), 0, 20000)
	}
	_, a := callPick(t, db, 0, "genre=ballad&gender=female")
	_, b := callPick(t, db, 0, "genre=ballad&gender=female")
	assert.NotEqual(t, pickIDs(a), pickIDs(b))
}
```

- [ ] **Step 2: 실패 확인**

Run: `TEST_DATABASE_URL=… TEST_REDIS_ADDR=… go test -p 1 ./internal/handler -run 'TestPick' -v`
Expected: 새 두 테스트 FAIL, 기존 `TestPick*` PASS

- [ ] **Step 3: 구현** — `pick.go` order by를 `airec.KnownFirst + ", coalesce(tj_score, 0) + popularity desc, coalesce(melon_likes, 0) desc, song_info_id"`로. godoc 문구만 고친다(swagger는 이미지 빌드 때 생성되므로 `docs/swagger.*`는 손대지 않는다).

- [ ] **Step 4: 통과 확인**

Run: `TEST_DATABASE_URL=… TEST_REDIS_ADDR=… go test -p 1 ./internal/handler -run 'TestPick' -v`
Expected: PASS(기존 `TestPickOrderAndLimit`도 — likes가 모두 5 미만이라 예전 인기 순 그대로)

- [ ] **Step 5: 커밋**

```bash
git add internal/handler/pick.go internal/handler/pick_test.go
git commit -m "feat(pick): 노래 뽑기는 멜론 좋아요 1만 이상 곡 중 무작위 100곡"
```

---

### Task 4: 전체 확인

- [ ] **Step 1:** `TEST_DATABASE_URL=… TEST_REDIS_ADDR=… go test -p 1 ./...` → 전부 PASS. `go vet ./...` 깨끗.
- [ ] **Step 2: 운영 규모 속도** — 복제본(`pg-cluster-2`, DB `singsong`, 읽기 전용)에서 태그 조건 후보 쿼리와 뽑기 쿼리를 `EXPLAIN ANALYZE`로 돌려 각각 실행 시간 기록. 기대: 기존 인기 순 쿼리와 비슷한 수준(수십 ms 안). 눈에 띄게 느리면 멈추고 보고.
- [ ] **Step 3: PR** — `superpowers:finishing-a-development-branch`로 PR까지. PR 본문에 배포 후 확인할 것: 같은 요청(뽑기 발라드, 태그 추천, 보관함 추천) 5번 열어 겹치는 곡 비율 전후 비교, 문턱 상향은 `KnownMinLikes` 한 줄.

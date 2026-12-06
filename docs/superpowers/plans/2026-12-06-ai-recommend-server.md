# AI 추천 다시 만들기 — 서버 구현 계획

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `POST /api/v2/recommend/recommendation/functionCallingWithTypes`가 문장을 조건으로 읽고(Gemini, 없으면 낱말표) 조건·의미 후보를 맞음·인기·사용자 맞춤 점수로 골라 20곡과 이유 라벨을 돌려준다. 사용자 성향 API와 곡 벡터 작업을 더한다.

**Architecture:** 새 패키지 `internal/airec`에 Gemini 호출(net/http REST), 문장 읽기, 후보, 점수, 이유, 벡터 작업을 둔다. 핸들러는 얇게 airec를 부른다. 벡터는 pgvector `song_embedding` 표, 성향은 `member_preference` 표. 새 Go 의존성은 넣지 않는다(벡터는 `'[...]'::vector` 문자열로 주고받는다).

**Tech Stack:** Go 1.24, gin, database/sql + pgx, go-redis v9, PostgreSQL 18 + pgvector, Gemini REST API.

**Spec:** `docs/superpowers/specs/2026-12-06-ai-recommend-design.md`

## Global Constraints

- 서버 응답 p50 1.5초, p95 3초. 문장 읽기 시간 제한 2초, 문장 벡터 1.5초, 둘은 동시에. 재시도 없음.
- Gemini 실패(키 없음, 429, 시간 초과, 깨진 JSON)는 에러가 아니다: 대체 읽기로 200.
- 가사 원문(`raw_song_info.lyrics`)은 읽지 않는다. 외부로 보내지 않고 응답·로그에도 없다. 검색 문장은 서버 로그에 찍지 않는다.
- 응답 경로·요청 `{userInput}`는 그대로. 곡마다 `reasons: string[]`만 더한다. `router/router_smoke_test.go`의 `smokeReqs`는 고치지 않는다.
- 점수 = 맞음 0.5 + 인기 0.3 + 사용자 맞춤 0.2. 20곡, 같은 가수 최대 3곡, MR·라이브는 문장이 말할 때만.
- 이유 라벨 최대 3개, 규칙으로(AI가 쓰지 않음).
- 벡터 768차원, 곡 글에 가사 원문 없음. `embed` 작업은 하루 요청 예산(`EMBED_DAILY_REQUESTS`)까지만, 429면 바로 멈춤.
- `GEMINI_API_KEY`가 비면 서버는 뜨고 AI는 대체 읽기로만, `embed`는 바로 끝남.
- 테스트: `go test -p 1 ./... -count=1`, `TEST_DATABASE_URL`(pgvector가 있는 Postgres)·`TEST_REDIS_ADDR`. 접속 값은 출력하지 않는다.
- 커밋 메시지 끝: 빈 줄 + `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

- 문장이 조건 없이 짧을 때("하이", "랩", "발라드") — 빈 목록이 아니라 인기 위주 20곡이 나와야 한다. → Task 5 `TestRecommendVagueQuery`.
- 벡터가 아직 없는 곡이 대부분일 때(배포 직후) — 의미 후보가 비어도 조건·인기 후보로 20곡. → Task 5 `TestRecommendWithoutEmbeddings`.
- 성향을 안 답했거나 행동 기록이 없는 새 사용자 — 맞춤 점수는 중립(0.5)이고 결과는 정상. → Task 4 `TestScoreNeutralForNewUser`.
- 가수만 쳤는데 가수 이름 표기가 다를 때("엠씨더맥스" vs "M.C the MAX") — `pg_trgm`으로 찾지 못하면 의미 검색으로라도 결과가 나온다. → Task 3 `TestFallbackUnknownArtistStillReturnsQuery`, Task 5 `TestRecommendVagueQuery`가 빈 목록 아님을 본다.
- 같은 곡의 원곡·MR·라이브, 같은 가수 곡이 목록을 채움 — Task 4 `TestSelectDiversity`.

---

### Task 1: 스키마 — pgvector, 새 표 2개, 테스트 DB

**Files:**
- Modify: `schema.sql` (맨 위 확장, 새 표 2개, 인덱스)
- Modify: `.github/workflows/image.yml` (postgres 서비스 이미지)
- Modify: `internal/pkg/testPG_test.go` (표 개수)
- Create: `docs/sql/2026-12-06-ai-recommend.sql` (운영에 돌릴 추가 전용 SQL)

**Interfaces:**
- Produces: 표 `song_embedding(song_info_id bigint primary key references song_info(song_info_id) on delete cascade, embedding vector(768) not null, text_hash text not null, updated_at timestamptz default now())`, 인덱스 `song_embedding_hnsw on song_embedding using hnsw (embedding vector_cosine_ops)`; 표 `member_preference(member_id bigint primary key references member(member_id) on delete cascade, vocal_range varchar(10), prefer_easy boolean, created_at timestamptz default now(), updated_at timestamptz default now())` + 기존 `set_updated_at` 트리거; `member_action(member_id, created_at)`·`member_action(song_info_id, created_at)` 인덱스.

- [ ] **Step 1:** 로컬 테스트 DB를 pgvector 이미지로: `docker run -d --name singsong-pgvector -e POSTGRES_PASSWORD=postgres -p 55435:5432 pgvector/pgvector:pg18` (기존 `singsong-pg18`은 그대로 둔다). 컨트롤러의 `test.sh`가 이 컨테이너를 가리키게 한다.
- [ ] **Step 2: 실패 테스트** `TestSchemaApplies`의 표 수 기대값을 31 → 33으로, 그리고 `select count(*) from pg_extension where extname='vector'` = 1을 단언하는 줄을 더한다.
- [ ] **Step 3:** `./test.sh -run TestSchemaApplies ./internal/pkg/` → FAIL.
- [ ] **Step 4:** `schema.sql` 1행 `create extension if not exists pg_trgm;` 다음에 `create extension if not exists vector;`, 위 표·인덱스·트리거를 더한다. `docs/sql/2026-12-06-ai-recommend.sql`에는 같은 것을 `if not exists`로만(운영에 두 번 돌려도 안전) 쓴다.
- [ ] **Step 5:** CI 서비스 이미지 `postgres:17` → `pgvector/pgvector:pg17`.
- [ ] **Step 6:** 전체 테스트 통과.
- [ ] **Step 7: 커밋** `feat: pgvector, song_embedding and member_preference tables`

### Task 2: Gemini 클라이언트

**Files:**
- Create: `internal/airec/gemini.go`, `internal/airec/gemini_test.go`
- Modify: `conf/config.go` (env 읽기)

**Interfaces:**
- Produces:
  - `type Gemini struct{ Key, BaseURL, Model, EmbedModel string; HTTP *http.Client }`
  - `func NewGeminiFromEnv() *Gemini` — `GEMINI_API_KEY`, `GEMINI_BASE_URL`(기본 `https://generativelanguage.googleapis.com`), `GEMINI_MODEL`(기본 `gemini-2.5-flash-lite`), `GEMINI_EMBED_MODEL`(기본 `gemini-embedding-001`). 키가 비면 `nil`을 돌려준다.
  - `func (g *Gemini) GenerateJSON(ctx context.Context, system, user string, schema map[string]any) ([]byte, error)` — `models/{Model}:generateContent`, `responseMimeType: application/json`, `responseSchema`.
  - `func (g *Gemini) Embed(ctx context.Context, texts []string, task string) ([][]float32, error)` — 1개면 `embedContent`, 여러 개면 `batchEmbedContents`(최대 100), `outputDimensionality: 768`, `taskType`은 `RETRIEVAL_QUERY` 또는 `RETRIEVAL_DOCUMENT`. 돌려주는 벡터는 길이 1로 맞춘다(768로 자르면 정규화가 안 돼 있다).
  - `var ErrRateLimited = errors.New("gemini rate limited")` (HTTP 429), 그 밖의 비 2xx는 상태 코드가 든 에러. 키는 `x-goog-api-key` 헤더로(URL에 넣지 않는다).
  - `func VectorLiteral(v []float32) string` → `"[0.1,0.2,...]"`.

- [ ] **Step 1: 실패 테스트** (`httptest.Server`로 가짜 Gemini):
  - `TestGenerateJSONSendsSchemaAndKeyHeader`: 요청 본문에 `responseSchema`가 있고, 헤더 `x-goog-api-key`가 키, URL 쿼리에 키 없음; 응답 `candidates[0].content.parts[0].text`를 그대로 돌려준다.
  - `TestGenerateJSON429IsRateLimited`: 429 → `errors.Is(err, ErrRateLimited)`.
  - `TestGenerateJSONRespectsContext`: 서버가 300ms 자고 ctx 100ms → 에러, 걸린 시간 < 250ms.
  - `TestEmbedBatchNormalizes`: 두 글 → 벡터 2개, 각 길이 768, 노름 1±1e-4, 요청에 `outputDimensionality: 768`, `taskType`.
  - `TestNewGeminiFromEnvNilWithoutKey`.
  - `TestVectorLiteral`: `[]float32{0.5,-1}` → `"[0.5,-1]"`.
- [ ] **Step 2:** 실행 → FAIL.
- [ ] **Step 3:** 구현.
- [ ] **Step 4:** 통과.
- [ ] **Step 5: 커밋** `feat: Gemini REST client for JSON output and embeddings`

### Task 3: 문장 읽기 (Gemini + 대체 읽기 + 캐시)

**Files:**
- Create: `internal/airec/query.go`, `internal/airec/fallback.go`, `internal/airec/query_test.go`, `internal/airec/fallback_test.go`

**Interfaces:**
- Consumes: Task 2 `Gemini.GenerateJSON`.
- Produces:
  - `type SongRef struct{ Title, Artist string }`
  - `type Query struct{ Songs []SongRef; Artists, Genres, Tags []string; Gender string /* male|female|mixed|"" */; YearFrom, YearTo int; Country, Difficulty /* easy|hard */, Vocal /* high|low */ string; Popular, WantMR, WantLive bool }`
  - `func (q Query) HasConditions() bool`
  - `type Vocab struct{ Genres, Countries []string }` — `func LoadVocab(ctx, db) (Vocab, error)`: `select distinct genre`, `select distinct country` (null·빈 값 제외).
  - `var Tags = []string{"classics","finale","high","low","rnb","breakup","ballads","dance","duet","ssum","carol","rainy","pop","office","wedding","military","hiphop","jpop","musical","band"}` 와 한국어 이름표 `TagLabel map[string]string`(breakup→"이별", ballads→"발라드", ssum→"썸", carol→"캐롤", duet→"듀엣", rainy→"비 오는 날", wedding→"축가", military→"군대", office→"회식", finale→"마무리", classics→"명곡", dance→"신나는", high→"고음", low→"저음", rnb→"알앤비", pop→"팝", hiphop→"힙합", jpop→"J-POP", musical→"뮤지컬", band→"밴드").
  - `func ParseWithGemini(ctx context.Context, g *Gemini, v Vocab, text string) (Query, error)` — 프롬프트에 v.Genres·v.Countries·Tags를 목록으로 준다. 돌아온 값 중 목록 밖 장르·나라·태그, 허용 밖 gender/difficulty/vocal은 버린다. YearFrom > YearTo면 둘 다 0.
  - `func ParseFallback(ctx context.Context, db *sql.DB, v Vocab, text string) Query` — 낱말표 + 가수·제목 `pg_trgm`(`similarity(artist_name, $1) > 0.4` 가장 높은 가수, 문장에서 "노래/추천/해줘/같은/비슷한" 따위를 뺀 나머지로).
  - `func Normalize(text string) string` (앞뒤 공백, 연속 공백 하나로, 255자(룬) 자르기)
  - `func ParseCached(ctx context.Context, rdb *redis.Client, g *Gemini, db *sql.DB, v Vocab, text string) (q Query, path string)` — 캐시 키 `airec:q:`+sha1(Normalize), 24시간. path는 `"cache"|"gemini"|"fallback"`. g가 nil이거나 Gemini 에러면 fallback(fallback 결과는 캐시하지 않는다). Gemini 호출 ctx 시간 제한 2초.
- 낱말표(최소, 구현자가 늘려도 됨): 발라드→Genres "발라드", 힙합·랩→"랩/힙합", 락·록→"록/메탈", 댄스→"댄스", 트로트→"트로트", 알앤비→"R&B/Soul"(각각 v.Genres에 있을 때만); 이별·헤어→breakup, 썸→ssum, 캐롤·크리스마스→carol, 축가·결혼→wedding, 듀엣·둘이→duet, 비 오는→rainy, 신나는·떼창·분위기→dance, 명곡·옛날→classics; 고음→Vocal high, 저음→Vocal low; 쉬운·쉽게·편하게→Difficulty easy, 어려운·고난도→hard; 남자·남성→male, 여자·여성→female, 혼성→mixed; `(\d{4})년대`→YearFrom=n, YearTo=n+9, `(\d{2})년대`(90년대)→19xx; 요즘·최신·최근→YearFrom=올해-3; 인기·유행·차트·핫한→Popular; 엠알·MR→WantMR; 라이브→WantLive; 일본·J-POP→Country 일본 값(있으면), 팝송·해외→해외 값(있으면).

- [ ] **Step 1: 실패 테스트**
  - `TestParseWithGeminiDropsUnknownValues`: 가짜 Gemini가 `{"genres":["발라드","없는장르"],"tags":["breakup","nope"],"gender":"male","difficulty":"medium"}` → Genres `["발라드"]`, Tags `["breakup"]`, Gender `"male"`, Difficulty `""`.
  - `TestFallbackEasyMaleBallad`: "쉬운 남자 발라드" → Difficulty easy, Gender male, Genres ["발라드"].
  - `TestFallback2000sBreakup`: "2000년대 이별 노래" → YearFrom 2000, YearTo 2009, Tags ["breakup"].
  - `TestFallbackArtist` (테스트 DB): song_info에 가수 "라이즈" 한 곡을 넣고 "라이즈 노래" → Artists ["라이즈"].
  - `TestFallbackUnknownArtistStillReturnsQuery`: "엠씨더맥스" (DB에 없음) → 에러 없이 Query, `HasConditions()==false`.
  - `TestParseCachedFallsBackOn429`: 가짜 Gemini 429 → path "fallback", Redis에 키 없음.
  - `TestParseCachedUsesCache`: 첫 호출 path "gemini", 두 번째 "cache", 가짜 서버 호출 1번.
  - `TestParseCachedSlowGemini`: 가짜 서버 3초 지연 → 2.2초 안에 path "fallback".
  - `TestNormalize`: "  쉬운   발라드 " → "쉬운 발라드", 300자 → 255룬.
- [ ] **Step 2:** FAIL 확인.
- [ ] **Step 3:** 구현.
- [ ] **Step 4:** 통과.
- [ ] **Step 5: 커밋** `feat: query parsing with Gemini, keyword fallback and cache`

### Task 4: 점수·고르기·이유 (순수 함수)

**Files:**
- Create: `internal/airec/score.go`, `internal/airec/score_test.go`

**Interfaces:**
- Consumes: Task 3 `Query`, `TagLabel`.
- Produces:
  - `type Candidate struct{ SongInfoID int64; Title, Artist, Genre, Gender string; Year int; Tags []string; IsMR, IsLive bool; TJ, MelonLikes, Actions, GroupActions float64; Sim, SeedSim, PersonalSim float64 /* -1이면 없음 */; EasyReviews, HardReviews int; CondMatched, CondTotal int; SeedTitle string }`
  - `type Pref struct{ VocalRange string /* high|mid|low|"" */; PreferEasy *bool }`
  - `type Scored struct{ Candidate; Score float64; Reasons []string }`
  - `func ScoreAll(q Query, p Pref, cs []Candidate) []Scored`
  - `func Select(scored []Scored, n int, rnd *rand.Rand) []Scored`
- 계산(정해진 값):
  - 맞음 = 조건이 있으면 `0.6*CondMatched/CondTotal + 0.4*max(Sim, SeedSim, 0)`, 없으면 `max(Sim, SeedSim, 0)`; 단 Sim·SeedSim이 모두 -1이고 조건도 없으면 0.
  - 인기 = `0.4*n(TJ) + 0.2*n(log1p(MelonLikes)) + 0.25*n(Actions) + 0.15*n(GroupActions)`, `n(x) = x / 후보 중 최댓값` (최댓값 0이면 0). `q.Popular`면 인기 가중치를 0.3 → 0.45, 맞음 0.5 → 0.35.
  - 맞춤 = 있는 값들의 평균, 하나도 없으면 0.5:
    - 음역대(q.Vocal이 비고 p.VocalRange가 있을 때만): high↔태그 high 1 / low↔태그 low 1 / mid↔둘 다 없음 1 / 아니면 0
    - 난이도(q.Difficulty가 비고 p.PreferEasy가 true일 때만, 평가 3개 이상): EasyReviews/(Easy+Hard)
    - 개인(PersonalSim ≥ 0): PersonalSim
  - 문장 조건: q.Vocal·q.Difficulty는 CondTotal에 들어가 맞음으로 처리된다(후보 쪽에서 셈).
  - 총점 = 0.5맞음 + 0.3인기 + 0.2맞춤(위 Popular 조정 포함).
  - 이유(기여 큰 순, 최대 3): `SeedSim ≥ 0.75`면 "{SeedTitle}와 비슷"; 인기 성분 ≥ 0.6이면 "인기"; TJ > 0이고 n(TJ) ≥ 0.5면 "요즘 차트"; 난이도 쉬움 비율 ≥ 0.6(평가 3개 이상)이면 "쉬움"; 태그 high/low면 "고음"/"저음"; 문장이 장르나 성별을 말했으면 "{남자|여자|혼성} {장르}"(있는 쪽만); 문장이 태그를 말했고 곡에 있으면 `TagLabel`; 문장에 연도가 있으면 "{연도/10*10}년대".
  - `Select`: 점수 내림차순, (정규화한 제목+가수) 중복은 첫 곡만, 같은 가수 최대 3곡, n곡. 점수 차 0.02 안인 이웃끼리만 rnd로 섞는다.
  - MR·라이브 거르기는 후보 단계(Task 5)에서 한다.

- [ ] **Step 1: 실패 테스트**
  - `TestScoreQueryBeatsPreference`: p.VocalRange "low", q.Vocal "high" → 태그 high 곡이 태그 low 곡보다 위.
  - `TestScoreNeutralForNewUser`: Pref{}·PersonalSim -1 → 맞춤 성분 0.5, 결과 개수 = 후보 수.
  - `TestScorePopularityOrdersEqualMatches`: 맞음이 같은 두 곡 중 TJ 높은 곡이 위.
  - `TestScorePopularQueryWeighting`: q.Popular면 인기 큰 곡이 맞음 큰 곡을 이긴다(값을 맞춰 설계).
  - `TestSelectDiversity`: 같은 가수 5곡 → 3곡만; "가시"·"가시 (MR)" 정규화 같은 제목은 하나.
  - `TestSelectDeterministicWithSeed`: 같은 rnd 시드 → 같은 결과.
  - `TestReasonsOrderAndLimit`: 비슷한 곡+인기+쉬움+고음 조건 → `["동경와 비슷","인기","쉬움"]`처럼 3개, 순서 고정.
- [ ] **Step 2:** FAIL.
- [ ] **Step 3:** 구현.
- [ ] **Step 4:** 통과.
- [ ] **Step 5: 커밋** `feat: scoring, diversity and reason labels`

### Task 5: 후보 모으기와 `Recommend`

**Files:**
- Create: `internal/airec/candidates.go`, `internal/airec/recommend.go`, `internal/airec/recommend_test.go`

**Interfaces:**
- Consumes: Task 2 `Gemini.Embed`, `VectorLiteral`; Task 3 `ParseCached`, `Vocab`, `Normalize`; Task 4 `ScoreAll`, `Select`, `Pref`.
- Produces:
  - `type Deps struct{ DB *sql.DB; RDB *redis.Client; Gemini *Gemini; Vocab func(context.Context) (Vocab, error) /* 1시간 메모리 캐시 */; Rand *rand.Rand; Now func() time.Time }`
  - `type User struct{ MemberID int64; Gender string; BirthYear int }`
  - `type Result struct{ Songs []Scored; Message string; Path string; Candidates int }`
  - `func Recommend(ctx context.Context, d Deps, u User, text string) (Result, error)` — 에러는 DB 에러뿐.
  - `func LoadPref(ctx context.Context, db *sql.DB, memberID int64) (Pref, bool /* answered */, error)`
- 흐름:
  1. `Normalize`; 문장 읽기(`ParseCached`)와 문장 벡터(`Embed` 1개, `RETRIEVAL_QUERY`, ctx 1.5초, Redis `airec:e:`+sha1, 24시간)를 goroutine 두 개로 동시에.
  2. 조건 후보(최대 300): `deleted_at is null`, MR·라이브는 `q.WantMR`/`q.WantLive`일 때만. 딱딱한 조건 = Artists(가수 일치), Gender(`artist_gender` 남성/여성/혼성), 연도 범위, Country, Genres. 부드러운 조건 = Tags·Vocal(태그 high/low)·Difficulty(평가 비율) — CondMatched/CondTotal로 센다. 딱딱한 조건으로 20곡 미만이면 Artists만 남기고 다시. 조건이 없으면 `tj_score + popularity`, `melon_likes` 순 상위 300.
  3. 의미 후보(최대 100): 문장 벡터가 있으면 `song_embedding` 코사인 이웃. `Sim = 1 - distance`.
  4. 곡 지정(`q.Songs`): 제목·가수 `pg_trgm`으로 곡을 찾아 그 곡 벡터 이웃 100곡(SeedSim, SeedTitle) + 같은 가수 곡.
  5. 합치기(song_info_id 기준), 각 후보에 인기 재료(`member_action` 90일 점수 합, 같은 성별·출생연도 ±5 사용자의 합 — 사용자가 익명(성별 "Unknown" 또는 출생연도 0)이면 0), 평가 수(`song_review` 옵션 1=쉬워요, 2=어려워요), 개인 유사도(그 사용자 `member_action` 곡이 3곡 이상이고 벡터가 있을 때 점수 가중 평균 벡터와의 코사인)를 채운다.
  6. `ScoreAll` → `Select(…, 20, d.Rand)`.
  7. Message: 결과 0곡이면 "검색 결과가 없습니다.", path가 fallback이면 "간단 검색 결과예요", 성향 음역대가 쓰였으면 "고음 자신 있음 기준으로 골랐어요" / "저음이 편한 기준으로 골랐어요", 아니면 "".
- 테스트 DB에서 벡터는 가짜 Gemini가 돌려주는 정해진 768차원 값(예: 한 축만 1)으로 만든다.

- [ ] **Step 1: 실패 테스트** (테스트 DB + 테스트 Redis + 가짜 Gemini)
  - `TestRecommendConditionAndPopularity`: 발라드·남성 곡 30개(tj_score 다르게)와 다른 장르 10개 → "남자 발라드" 결과 20곡 모두 발라드·남성, 첫 곡이 tj_score 최고.
  - `TestRecommendWithoutEmbeddings`: `song_embedding` 비어 있고 Gemini nil → 20곡, path "fallback", Message "간단 검색 결과예요".
  - `TestRecommendVagueQuery`: "하이" → 결과 0곡이 아니다(인기 후보).
  - `TestRecommendExcludesMRAndLive`: MR·라이브 곡이 결과에 없다; "가시 MR" 같은 문장(WantMR)이면 들어온다.
  - `TestRecommendSeedSong`: "동경 같은 노래" + 가짜 Gemini Songs [{동경,박효신}] + 벡터가 가까운 곡 → 그 곡의 Reasons 첫째가 "동경와 비슷".
  - `TestRecommendUsesPreference`: member_preference vocal_range high → Message "고음 자신 있음 기준으로 골랐어요", 태그 high 곡이 위.
  - `TestRecommendGeminiDownStillFast`: 가짜 Gemini가 모든 요청에 3초 지연 → `Recommend`가 2.5초 안에 끝나고 결과가 있다.
- [ ] **Step 2:** FAIL.
- [ ] **Step 3:** 구현.
- [ ] **Step 4:** 통과.
- [ ] **Step 5: 커밋** `feat: candidate retrieval and Recommend`

### Task 6: 핸들러·성향 API·라우터

**Files:**
- Modify: `internal/handler/functionCallingWithTypesRecommendation.go`
- Create: `internal/handler/memberPreference.go`, `internal/handler/memberPreference_test.go`, `internal/handler/aiRecommend_test.go`
- Modify: `router/router.go`, `main.go` (시작 로그 `disabled deps`에 "GEMINI_API_KEY empty: AI search uses keyword fallback")

**Interfaces:**
- Consumes: Task 5 `Recommend`, `Deps`, `User`, `LoadPref`; Task 2 `NewGeminiFromEnv`.
- Produces:
  - `type AiSongResponse struct{ FunctionCallingDetailResponse; Reasons []string `json:"reasons"` }` (임베드라 JSON은 평평하다), `FunctionCallingWithTypesResponse.Songs`는 `[]AiSongResponse`.
  - `func FunctionCallingWithTypesRecommedation(db *sql.DB, rdb *redis.Client, deps airec.Deps) gin.HandlerFunc`
  - `func GetMemberPreference(db *sql.DB) gin.HandlerFunc` → 200 `{vocalRange: string|null, preferEasy: bool|null, answered: bool}`
  - `func PutMemberPreference(db *sql.DB) gin.HandlerFunc` ← `{vocalRange: "high"|"mid"|"low"|null, preferEasy: bool|null}`, 다른 값이면 400. upsert, 200.
  - 라우트: `member.GET("/preference", AuthMiddleware, …)`, `member.PUT("/preference", AuthMiddleware, …)` (`/api/v1/member` 그룹). `SetupRouter` 시그니처는 그대로 — 안에서 `airec.Deps`를 만든다(`NewGeminiFromEnv()`, Vocab 1시간 캐시, `rand.New(rand.NewSource(time.Now().UnixNano()))`, `time.Now`).
- 핸들러: 지금의 memberId·gender·birthYear·바인딩 검사 순서와 응답을 그대로 두고, 빈 `userInput`(정리 뒤)은 400. `Recommend` 뒤 곡 정보(보관 여부, 보관 수, 댓글 수, 멜론 링크, 영상 id)는 옛 Go 코드가 하던 대로 채운다(커밋 `77a0c6f`의 `internal/handler/functionCallingWithTypesRecommendation.go` 137-247행 참고). `llm_search_log`에 (memberId, 정리한 문장) 저장은 goroutine으로. 로그는 `airec path=%s cands=%d songs=%d took=%s`만.
- swag 주석: 새 두 경로에 `@Router`, 응답에 reasons.

- [ ] **Step 1: 실패 테스트**
  - `TestAiRecommendReturnsReasons` (테스트 DB, JWT 컨텍스트 흉내): 200, `data.songs[0].reasons`가 배열, 기존 필드(songId, songName, isKeep…) 그대로, `data.message` 있음.
  - `TestAiRecommendEmptyInput400`: `{"userInput":"   "}` → 400.
  - `TestAiRecommendLogsSearch`: 호출 뒤 `llm_search_log`에 한 줄(최대 1초 기다림).
  - `TestPreferenceRoundTrip`: GET → answered false; PUT {high, true} → GET {high, true, answered true}; PUT {null, null} → answered true, 값 null.
  - `TestPreferenceRejectsBadValue`: vocalRange "super" → 400.
  - 스모크 테스트(`router_smoke_test.go`)는 고치지 않고 통과.
- [ ] **Step 2:** FAIL.
- [ ] **Step 3:** 구현. `swag init -g main.go -o docs`(v1.16.3)로 docs 다시 생성.
- [ ] **Step 4:** 전체 테스트 통과, `go vet ./...`.
- [ ] **Step 5: 커밋** `feat: AI recommendation handler, member preference API`

### Task 7: 곡 벡터 작업 `embed`

**Files:**
- Create: `internal/airec/embed.go`, `internal/airec/embed_test.go`
- Modify: `main.go` (`server embed` 모드)

**Interfaces:**
- Consumes: Task 2 `Gemini.Embed`, `VectorLiteral`; Task 3 `TagLabel`.
- Produces:
  - `func SongText(r SongRow) string` — 줄마다: "제목: …", "가수: …", 있으면 "장르: …", "발매: {연도}년", "나라: …", "가수 성별: …", "가수 유형: …", 켜진 태그를 `TagLabel`로 "상황: 이별, 발라드", "가사 요약: …". 가사 원문 없음.
  - `type SongRow struct{ ID int64; Title, Artist, Genre, Country, Gender, ArtistType, Summary string; Year int; Tags []string }`
  - `func RunEmbed(ctx context.Context, db *sql.DB, g *Gemini, budget int) (embedded int, err error)` — g가 nil이면 (0, nil). 벡터가 없거나 `text_hash`(sha1(SongText))가 다른 곡을 `song_info_id` 순으로 100곡씩, `RETRIEVAL_DOCUMENT`로 임베딩해 upsert. 요청 수가 budget에 닿거나 `ErrRateLimited`면 그때까지 저장한 것을 두고 멈춘다(429는 에러가 아님). 한 묶음 사이 1초 쉰다.
  - main: `server embed` → `budget = EMBED_DAILY_REQUESTS`(정수, 비거나 0이면 100), 끝나면 `embed done: %d songs` 로그와 exit 0, DB 에러면 exit 1.

- [ ] **Step 1: 실패 테스트**
  - `TestSongTextHasNoLyricsAndKoreanTags`: 태그 breakup·ballads 켠 곡 → "상황: 이별, 발라드" 포함; raw_song_info에 가사가 있어도 SongText에 그 글이 없다(테스트 DB에 넣고 확인).
  - `TestRunEmbedOnlyChanged`: 3곡 → 1차 3곡 저장; 한 곡 장르를 바꾸면 2차에 1곡만.
  - `TestRunEmbedBudget`: 250곡, budget 2 → 200곡 저장, 요청 2번.
  - `TestRunEmbedStopsOn429`: 두 번째 요청 429 → 100곡 저장, err nil.
  - `TestRunEmbedNoKey`: g nil → (0, nil).
- [ ] **Step 2:** FAIL.
- [ ] **Step 3:** 구현.
- [ ] **Step 4:** 통과.
- [ ] **Step 5: 커밋** `feat: embed job for song vectors`

### Task 8: 배포 설정 (my-k8s-platform, 컨트롤러가 한다)

**Files (my-k8s-platform):**
- Modify: `argocd-apps/charts/singsong/files/schema.sql` (백엔드 `schema.sql` 그대로 복사)
- Create/Modify: `argocd-apps/charts/singsong/templates/` 아래 embed CronJob(기존 chart CronJob 모양 따라: `args: ["embed"]`, `schedule: "10 17 * * *"`, `timeZone: Asia/Seoul`, `concurrencyPolicy: Forbid`, `activeDeadlineSeconds: 3300`, `env.EMBED_DAILY_REQUESTS`는 values에서, 기본 100)
- Modify: `argocd-apps/environments/dev-avp/values-singsong.yaml` (서버 이미지 태그 — 백엔드 머지 뒤 sha)

- [ ] **Step 1:** `helm template`으로 렌더링해 CronJob이 나오는지 확인.
- [ ] **Step 2:** PR. 머지는 사용자가 "머지해"라고 할 때만.
- [ ] **Step 3:** 사용자에게 운영 SQL(`docs/sql/2026-12-06-ai-recommend.sql`)을 넘긴다 — 서버 이미지보다 먼저 돌려야 한다(새 표가 없으면 성향 API가 500). `create extension vector`가 singsong 역할로 안 되면 `postgres` 사용자로.

### Task 9: 품질·속도 검사 (배포 뒤, 컨트롤러가 한다)

- [ ] **Step 1:** dump(`~/Library/Mobile Documents/com~apple~CloudDocs/StudyNotes/싱송생송/dump.sql`) `llm_search_log`에서 상위 30문장 + 무작위 30문장을 `~/Downloads/프로젝트/singsong-sample-sql/ai-eval.txt`로(레포 밖).
- [ ] **Step 2:** 시험 계정(계정 만들기는 사용자 허락 뒤, 기존 샘플 계정 provider='SAMPLE'로 토큰을 받을 수 있으면 그것) 토큰으로 운영 API에 60문장을 돌려 결과(제목·가수·이유)와 걸린 시간을 `ai-eval-result.md`(레포 밖)로. p50·p95 계산.
- [ ] **Step 3:** 사용자에게 보인다. 키 켜기 전(대체 읽기)과 켠 뒤 두 번.

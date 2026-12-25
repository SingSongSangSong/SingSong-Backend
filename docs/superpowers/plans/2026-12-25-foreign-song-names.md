# 외국인용 곡 이름과 검색 (1단계) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 영어 제목("Spring Day"), 로마자 발음("bomnal"), 가수의 영어 이름("BTS")으로 곡을 찾고, 곡 id로 그 이름들을 받는다.

**Architecture:** 이름은 새 표 `song_foreign_name`에 둔다. 크롤러가 발음을 계산해 채우고, 공식 영어 이름은 확인된 파일로 한 번 넣는다. 서버는 검색어에 한글이 없을 때만 이 표를 함께 본다.

**Tech Stack:** Python 3.13 + psycopg (SingSong-TJCrawl), Go + Gin + sqlboiler + Postgres pg_trgm (SingSong-Backend)

**Spec:** `docs/superpowers/specs/2026-12-25-foreign-users-design.md` 1절. 2~5단계는 따로 계획한다.

**설계와 달라진 점:** 설계는 `song_info`에 칸 세 개를 더한다고 했다. 서버의 sqlboiler 모델이 `song_info.*`를 읽어 칸을 미리 더하면 돌고 있는 서버의 곡 조회에 영향을 줄 수 있으므로 따로 표를 둔다. 하는 일은 같다.

## Global Constraints

- 한글이 든 검색어의 결과와 순서는 그대로다. 한글은 `[가-힣ㄱ-ㅎㅏ-ㅣ]`.
- 공식 영어 제목을 확인하지 못하면 비워 둔다. 직역해서 지어내지 않는다.
- 띄어쓰기와 대소문자는 무시한다.
- 이름 주소는 한 번에 1~100곡.
- 운영 DB 쓰기는 사용자 승인 뒤에만. 표를 먼저 만들고 서버를 배포한다.
- 새 라이브러리를 넣지 않는다.
- 크롤러 작업은 `SingSong-TJCrawl/.claude/worktrees/foreign-names`(브랜치 `claude/foreign-names`, `origin/main`에서)에서 한다.

## Review Focus

- 짧은 영어 검색어("na", "IU")가 발음 중간에 우연히 들어간 곡으로 결과를 채움 → 발음은 4글자부터 중간 일치 (Task 2)
- 이름이 아직 없는 곡·신곡 → 지금처럼 원래 제목으로 찾아짐 (Task 2)
- "100%", "_", "'" 같은 검색어 → 와일드카드가 아니라 글자로 다룸 (Task 2)
- 발음 채우기가 실패함 → 이미 넣은 신곡과 차트는 남음 (Task 1)
- 확인된 영어 이름이 있는 곡에 발음을 다시 채움 → 영어 이름이 지워지지 않음 (Task 1)

---

### Task 1: 크롤러가 발음을 채운다

**Files:** Modify `crawl.py`, `README.md`(모드 표). Test: `tests/test_roman.py`

**Interfaces:**
- Produces: `romanize(text: str) -> str`, `ensure_foreign_name(conn) -> None`, `fill_roman(conn) -> int`, 모드 `roman`
- Produces (표, Task 2와 똑같이):

```sql
create table if not exists song_foreign_name (
    song_info_id bigint primary key,
    name_en text not null default '',     -- 확인된 공식 영어 제목만
    name_roman text not null default '',  -- 크롤러가 계산
    artist_en text not null default '',   -- 확인된 공식 영어 표기만
    updated_at timestamptz not null default now()
);
```

- [ ] **Step 1: 실패하는 테스트**

```python
@pytest.mark.parametrize("ko, roman", [
    ("봄날", "bomnal"), ("좋은 날", "joeun nal"), ("밤편지", "bampyeonji"),
    ("사랑했지만", "saranghaetjiman"), ("신라", "silla"), ("독립문", "dongnimmun"),
    ("종로", "jongno"), ("같이", "gachi"), ("좋고", "joko"), ("축하", "chukha"),
    ("앉아", "anja"), ("읽어", "ilgeo"), ("없는", "eomneun"), ("꽃길", "kkotgil"),
    ("너의 의미", "neoui uimi"), ("벚꽃 엔딩", "beotkkot ending"),
    ("Love Dive", "Love Dive"), ("2002년 (Feat. 민수)", "2002nyeon (Feat. minsu)"), ("夜に駆ける", "夜に駆ける"),
])
def test_romanize(ko, roman):
    assert crawl.romanize(ko) == roman
```

`test_fill_roman(conn)`: 한글 제목 곡은 `name_roman`이 채워지고, 한글이 없는 제목은 행이 생기지 않는다. `name_en='Spring Day'`이고 발음이 빈 행은 발음만 채워지고 영어 제목은 남는다. 두 번째 실행은 0을 돌려준다.
`test_new_keeps_songs_when_roman_fails(monkeypatch)`: `main(["new"])`에서 `fill_roman`이 `psycopg.Error`를 내면, 그 전에 `conn.commit()`이 불렸고 종료 코드는 1이다.

- [ ] **Step 2:** `TEST_DATABASE_URL=… pytest tests/test_roman.py -q` → `romanize` 없음으로 FAIL
- [ ] **Step 3: 구현.** 국립국어원 로마자 표기법. 한글이 이어진 구간 안에서만 다음 순서로 바꾸고, 나머지 글자는 그대로 둔다.
  1. 받침 ㄷ·ㅌ(ㄾ) + 이 → ㅈ·ㅊ. 받침 ㅎ(ㄶ·ㅀ) + ㄱ·ㄷ·ㅈ → ㅋ·ㅌ·ㅊ, ㅎ + ㅇ이면 ㅎ은 사라짐. ㄱ·ㄷ·ㅂ 뒤의 ㅎ은 h로 남긴다.
  2. 받침 + ㅇ → 받침(겹받침은 뒤엣것)이 다음 첫소리로. ㅇ 받침은 그대로.
  3. 남은 받침을 ㄱㄴㄷㄹㅁㅂㅇ 중 하나로.
  4. ㄱ·ㄷ·ㅂ + ㄴ·ㅁ → ㅇ·ㄴ·ㅁ. ㄱ·ㄷ·ㅂ·ㅁ·ㅇ 뒤의 ㄹ → ㄴ(앞소리도 같이 콧소리로). ㄴ+ㄹ, ㄹ+ㄴ → ll. ㄹ+ㄹ → ll.
  5. 된소리되기는 적지 않는다.

  `fill_roman`: `deleted_at is null`이고 제목에 한글이 있으며 행이 없거나 `name_roman = ''`인 곡을 읽어 `on conflict (song_info_id) do update set name_roman = excluded.name_roman, updated_at = now()`.
  `main`: `new`·`chart`는 `run(...)` 뒤 `conn.commit()`, 이어서 `ensure_foreign_name`, `fill_roman`. `psycopg.Error`는 `CrawlError`로 바꿔 종료 코드 1로 보이게 한다. 모드 `roman`은 뒤의 둘만 한다.
- [ ] **Step 4:** `pytest -q` → 전부 PASS
- [ ] **Step 5:** Commit `feat: 한글 제목의 로마자 발음을 채운다`

### Task 2: 서버 검색이 영어 이름과 발음도 본다

**Files:** Modify `schema.sql`, `internal/handler/searchV2.go`. Create `docs/sql/2026-12-25-foreign-names.sql`. Test: `internal/handler/search_pg_test.go`

**Interfaces:**
- Consumes: Task 1의 표
- `searchSongsByName`, `searchSongsByArtist`의 이름과 인자는 그대로다. 부르는 곳(검색, 코노 방)은 고치지 않는다.

- [ ] **Step 1: 실패하는 테스트.** 곡: 봄날(방탄소년단, en `Spring Day`, roman `bomnal`, artist_en `BTS`), 좋은 날(IU, en `Good Day`, roman `joeun nal`, 좋아요 100), Good Day For You(다른 가수, 이름 행 없음, 좋아요 900), 나비(roman `nabi`), 하나(roman `hana`).

| 함수 | 검색어 | 기대 |
|---|---|---|
| 제목 | `spring day`, `SpringDay`, `bom nal`, `bomnal` | 봄날이 첫 번째 |
| 제목 | `Good Day` | 좋은 날, Good Day For You 순 |
| 제목 | `na` | 나비는 있고 하나는 없음 |
| 제목 | `omna` | 봄날 |
| 제목 | `_`, `%` | 이름 행이 있는 곡이 딸려 나오지 않음 |
| 가수 | `bts` | 봄날 |
| 제목 | `봄`, `ㅂㄴ` | 새 표가 비었을 때와 결과가 같음 |

- [ ] **Step 2:** `TEST_DATABASE_URL=… go test ./internal/handler -run TestSearchSongs` → 새 테스트만 FAIL
- [ ] **Step 3: 구현.** `searchSongs` 앞에서 한글이 없는 검색어를 새 함수 `searchSongsLatin(ctx, db, col string, kws []string, limit, offset int) (models.SongInfoSlice, error)`로 보낸다. 지금 함수는 그대로 둔다.
  - `left join song_foreign_name f`. 제목은 `song_name`, `f.name_en`, `f.name_roman`, 가수는 `artist_name`, `f.artist_en`을 띄어쓰기 없이 비교한다.
  - 순서: 완전히 같음 → 앞부분이 같음 → 중간에 있음, 원곡이 MR·라이브보다 먼저, 좋아요 순, id 순. 가수의 "완전히 같음"은 지금처럼 괄호 앞을 쉼표로 나눈 이름 중 하나와 같은지다.
  - `f.name_roman`의 중간 일치는 검색어가 4글자 이상일 때만.
  - `schema.sql`과 배포용 SQL에 표와 `gin (replace(칸, ' ', '') gin_trgm_ops)` 색인 세 개.
- [ ] **Step 4:** 같은 명령과 `go test ./...` → PASS
- [ ] **Step 5:** Commit `feat(search): 영어 제목·발음·가수 영어 이름으로도 찾는다`

### Task 3: 곡 이름을 돌려주는 주소

**Files:** Create `internal/handler/foreignName.go`, `internal/handler/foreignName_test.go`. Modify `router/router.go`, `docs/`(swagger)

**Interfaces:**
- Produces: `POST /api/v1/songs/names`, `AuthMiddleware`. 본문 `{"songIds":[1,2]}` → `data: [{"songId":1,"nameEn":"Spring Day","nameRoman":"bomnal","artistEn":"BTS"}]`
- Produces: `func SongForeignNames(db *sql.DB) gin.HandlerFunc`

- [ ] **Step 1: 실패하는 테스트:** 이름이 있는 곡만 돌려준다. 없는 id와 이름 행이 없는 곡은 빠진다. 하나도 없으면 `[]`(null이 아님). 0개와 101개는 400. 같은 id 두 번은 한 번만.
- [ ] **Step 2:** `go test ./internal/handler -run TestSongForeignNames` → FAIL
- [ ] **Step 3: 구현**하고 `/sung` 옆에 등록한다.
- [ ] **Step 4:** `go vet ./... && go test ./...` → PASS
- [ ] **Step 5:** Commit `feat(songs): 곡의 영어 제목과 발음을 돌려주는 주소`

### Task 4: 공식 영어 이름을 모을 준비

**Files:** Create `singsong-sample-sql/song-en/`(레포 밖, `song-desc`와 같은 방식): `export.sql`, `PROMPT.md`, `check.py`, `gen_sql.py`

- [ ] **Step 1: `check.py`의 자체 점검**(`python3 -I check.py --self-test`): 빠진 id, 근거 없는 `name_en`, 한글이 든 `name_en`·`artist_en`, 허용하지 않은 `source` 종류를 각각 잡는다.
- [ ] **Step 2: 구현.**
  - `export.sql`: 인기 가요(`country = 'KOR'`, 또는 비어 있고 제목이나 가수에 한글이 있음)를 제목·가수로 묶어 좋아요 순 3,000개. 묶인 `song_info_id`를 모두 담는다. 읽기만 한다.
  - 결과 한 줄: `{"ids":[…],"name_en":"","artist_en":"","source":"youtube_official|music_service|album|none","source_url":""}`
  - `PROMPT.md`: 설계의 "확인으로 치는 것"을 그대로 적는다. 팬 번역과 가사 사이트 금지, 못 찾으면 빈 값과 `none`.
  - `gen_sql.py`: `load.sql`(영어 칸만 upsert)과 `rollback.sql`(이번에 넣은 id의 영어 칸을 전 값으로).
- [ ] **Step 3:** 로컬 DB에 3줄짜리 결과를 넣고 되돌려 전과 같은지 본다.
- [ ] **Step 4:** 100곡으로 먼저 해 보고 채운 비율과 든 양을 사용자에게 보인 뒤, 나머지를 할지 묻는다.

### 내보내는 순서 (사용자 승인 뒤)

1. 운영 DB에 `docs/sql/2026-12-25-foreign-names.sql`
2. 크롤러 머지·배포 → `roman` 한 번 실행
3. 서버 머지·배포 → 운영에서 `bomnal`과 `봄날` 검색 확인
4. 영어 이름: 무작위 100곡을 다시 확인해 틀린 것이 3곡 미만이면 사용자에게 보여 주고 `load.sql`

# 여행객 검색 (1/3) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 번체(`鄧紫棋`), 악센트(`ROSÉ`), 가수의 영어 이름(`Aimyon`, `Utada Hikaru`)으로도 노래를 찾는다.

**Architecture:** 한글이 없는 검색어만 고친다. 검색어를 간체로 바꾼 것과 악센트를 뗀 것을 함께 찾고, 원래 글자로 맞은 곡을 먼저 둔다. 가수 영어 이름은 이미 있는 `song_foreign_name.artist_en`에 채우고, 화면에는 한글 이름인 가수만 영어로 보인다.

**Tech Stack:** Go + Gin + sqlboiler + Postgres pg_trgm, Python 3.13 + psycopg(SingSong-TJCrawl)

**Spec:** `docs/superpowers/specs/2026-12-27-traveler-songs-design.md` 5절. 나머지 계획: `2026-12-27-starter-songs.md`(2/3), `2026-12-27-traveler-app.md`(3/3).

## Global Constraints

- 한글(`[가-힣ㄱ-ㅎㅏ-ㅣ]`)이 든 검색어의 결과와 순서는 그대로다.
- 한자·악센트가 없는 검색어(`spring day`, `bts`)의 결과와 순서도 그대로다.
- 확인하지 못한 영어 이름은 비운다. 지어내지 않는다.
- 새 Go 라이브러리를 넣지 않는다. `golang.org/x/text`는 이미 간접 의존성이라 직접 의존성으로 바꿔 써도 된다.
- 운영 DB 쓰기, 머지, 배포는 사용자 승인 뒤에만.
- 서버 테스트는 `TEST_DATABASE_URL`(로컬, 실행할 때마다 비워짐)이 있어야 돈다. 운영 주소를 넣지 않는다.

## Review Focus

- `愛`처럼 한 글자 검색: 일본 곡이 중국 곡에 밀리지 않는다 → Task 1
- 검색 2쪽: 같은 곡이 다시 나오거나 빠지지 않는다 → Task 1
- `Mayday`처럼 가수 이름이 다른 곡의 제목이기도 함: 웹 찾기에서 가수의 곡이 먼저 나오는 지금 규칙이 숨긴 영어 이름에도 적용된다 → Task 2
- 한글 가수(방탄소년단)는 여전히 `BTS`로 보인다 → Task 2
- 크롤러: 같은 가수에 영어 이름이 두 가지면 아무것도 옮기지 않는다 → Task 3

---

### Task 1: 검색어의 다른 글자로도 찾는다

**Files:**
- Create: `internal/handler/searchFold.go`, `internal/handler/hant.txt`, `internal/handler/searchFold_test.go`
- Modify: `internal/handler/searchV2.go:432-545`
- Test: `internal/handler/search_pg_test.go`

**Interfaces:**
- Produces: `func searchFold(s string) string` — 번체를 간체로, 악센트를 뗀 글자로. 바뀐 게 없으면 `s` 그대로.
- `searchSongsByName`, `searchSongsByArtist`의 이름과 인자는 그대로다. 부르는 곳은 고치지 않는다.

- [ ] **Step 1: 글자 표를 넣는다.** OpenCC(`github.com/BYVoid/OpenCC`, Apache-2.0)의 `data/dictionary/TSCharacters.txt`에서 줄마다 번체 한 글자와 첫 번째 간체 한 글자만 남겨 `번체간체` 두 글자씩 `hant.txt`에 적는다. 두 글자가 같은 줄은 뺀다. 첫 줄은 `# OpenCC TSCharacters, Apache-2.0, https://github.com/BYVoid/OpenCC`.

- [ ] **Step 2: 실패하는 테스트**

```go
func TestSearchFold(t *testing.T) {
	for in, want := range map[string]string{
		"鄧紫棋": "邓紫棋", "小幸運": "小幸运", "告白氣球": "告白气球", "周杰伦": "周杰伦",
		"ROSÉ": "ROSE", "Beyoncé": "Beyonce", "Mỹ Tâm": "My Tam", "Hoàng Châu": "Hoang Chau",
		"が": "が", "パ": "パ", "봄날": "봄날", "spring day": "spring day", "": "",
	} {
		assert.Equal(t, want, searchFold(in), in)
	}
}
```

`search_pg_test.go`의 `TestSearchSongsFolded`. 곡은 `addSearchSong(제목, 가수, 번호, 좋아요)`: 1 `光年之外`/`G.E.M.邓紫棋`/nil, 2 `小幸运`/`田馥甄`/nil, 3 `愛`/`米津玄師`/nil, 4 `爱`/`莫文蔚`/9000, 5 `APT.`/`로제(ROSE),Bruno Mars`/10, 6 `First Love`/`宇多田ヒカル`/900, 7 `Automatic`/`宇多田ヒカル`/100. 6·7의 `artist_en`은 `Hikaru Utada`.

| 함수 | 검색어 | 기대 |
|---|---|---|
| 가수 | `鄧紫棋` | 1 |
| 제목 | `小幸運` | 2 |
| 제목 | `愛` | 3, 4 (원래 글자가 먼저, 좋아요가 적어도) |
| 제목 | `爱` | 4 |
| 제목, limit 1, offset 0과 1 | `愛` | 3, 그다음 4 |
| 가수 | `ROSÉ` | 5 |
| 가수 | `Hikaru Utada`, `Utada Hikaru`, `utada` | 6, 7 |
| 가수, limit 1, offset 1 | `Utada Hikaru` | 7 |
| 가수, limit 20, offset 20 | `Hikaru Utada` | 빈 목록 |
| 제목 | `first love utada hikaru`, `小幸運 田馥甄` | 6 / 2 |

- [ ] **Step 3:** `go test ./internal/handler -run 'TestSearchFold|TestSearchSongs'` → 새 테스트만 FAIL
- [ ] **Step 4: 구현.**
  - `searchFold`: 라틴 글자만 NFD로 풀어 결합 부호를 뗀다(가나의 탁점과 한글은 건드리지 않는다). 그다음 `hant.txt`로 한 글자씩 바꾼다.
  - `searchSongsLatin`: `kws` 중 `searchFold`가 바꾸는 것이 있으면 바꾼 것을 `kws`에 더하고, 순서 맨 앞에 "원래 `kws`가 `col`이나 `names`에 들어 있음"을 내림차순으로 둔다. 바뀐 것이 없으면 만들어지는 SQL이 지금과 같다.
  - `searchSongsByWords`: 낱말마다 그 낱말이나 `searchFold`한 낱말 중 하나가 있으면 맞은 것으로 친다.
  - `searchSongsByArtist`: 한글이 없고, 하나도 없고, `searchWords`가 두 개 이상이면 모든 낱말이 `artist_name`과 `artist_en`을 이은 글에 든 곡을 찾는다. 순서는 원곡 먼저, 좋아요, id. offset 규칙은 `searchSongsByName`과 같다: 첫 쪽이 이름 그대로 맞은 검색이면 다른 곡을 붙이지 않는다.
- [ ] **Step 5:** 같은 명령, 이어서 `go vet ./... && go test ./...` → PASS. 기존 검색 테스트의 기대값은 고치지 않는다.
- [ ] **Step 6: Commit** `feat(search): 번체, 악센트, 이름 순서가 달라도 찾는다`

### Task 2: 한글이 없는 가수는 원래 이름으로 보인다

**Files:**
- Modify: `internal/handler/foreignName.go`, `internal/handler/webSongs.go:118-123`, `internal/handler/singSongs.go:75-125,167-205`
- Test: `internal/handler/foreignName_test.go`, `internal/handler/singSongs_test.go`, `internal/handler/webSongs_test.go`

**Interfaces:**
- Produces: `ForeignName`에 밖으로 안 나가는 칸 `singer string`(적힌 `artist_en` 그대로, 찾기에만 쓴다). `ArtistEn`은 `artist_name`에 `[가-힣]`이 있을 때만 채운다. 앱, 방 화면, 푸시는 지금처럼 `ArtistEn`을 읽는다.

- [ ] **Step 1: 실패하는 테스트**
  - `TestSongForeignNames`에 곡 4 `マリーゴールド`/`あいみょん`, `artist_en` `Aimyon`을 더한다 → 응답의 `artistEn`은 `""`. 이름이 하나도 안 남아도 행은 나와도 된다. 방탄소년단은 `BTS` 그대로.
  - `TestSingArtistsJapanese`: あいみょん 곡 2개(둘 다 `Aimyon`), 방탄소년단 곡 1개(`BTS`). `bySlug["aimyon"].Name == "あいみょん"`, `KPop == false`(country `JPN`), `pickSing`의 `Artist`는 `あいみょん`과 `BTS`, `ArtistSlug`는 `aimyon`과 `bts`.
  - `TestWebSongRowsHiddenName`: `Aimyon Story`/`다른 가수`/9000, `マリーゴールド`/`あいみょん`(`Aimyon`)/10 → `webSongRows("Aimyon")`의 첫 곡은 あいみょん.
- [ ] **Step 2:** `go test ./internal/handler -run 'TestSongForeignNames|TestSingArtists|TestWebSongRows'` → 새 기대만 FAIL
- [ ] **Step 3: 구현.** `singArtist`의 주소는 `artist_en`(없으면 이름)에서, `Name`은 한글 가수만 `artist_en`에서 만든다. `singQuery`도 같은 규칙으로 `Artist`를 채운다.
- [ ] **Step 4:** `go vet ./... && go test ./...` → PASS
- [ ] **Step 5: 속도.** 새 검색 SQL을 운영 DB에서 읽기만으로 `explain analyze`한다: `愛`, `鄧紫棋`, `Hikaru Utada`, `spring day`. 색인을 타는 검색은 0.1초, 낱말 검색은 0.5초를 넘지 않는다. 넘으면 PR 전에 고친다.
- [ ] **Step 6:** 운영과 같은 곡으로 한글 검색 20개를 지금 서버와 새 코드에서 비교해 순서까지 같은지 본다.
- [ ] **Step 7: Commit** `feat(names): 한글이 아닌 가수 이름은 원래대로 보인다`, 푸시, PR.

### Task 3: 새 곡에 가수 영어 이름을 옮긴다 (SingSong-TJCrawl)

**Files:** Modify `crawl.py`(`fill_roman` 아래와 `main`에서 `fill_roman`을 부르는 곳), `README.md`. Test: `tests/test_roman.py`. 작업 폴더는 `SingSong-TJCrawl/.claude/worktrees/artist-en`(브랜치 `claude/artist-en`, `origin/main`에서).

**Interfaces:**
- Produces: `fill_artist_en(conn) -> int` — `artist_en`이 빈 곡에, `artist_name`이 똑같은 곡들의 비어 있지 않은 `artist_en`이 **한 가지뿐일 때만** 그 값을 넣는다. 커밋은 하지 않는다. 채운 수.

- [ ] **Step 1: 실패하는 테스트** `test_fill_artist_en_copies_only_a_single_name`
  - `あいみょん` 옛 곡(`Aimyon`)과 새 곡(행 없음) → 새 곡이 `Aimyon`
  - `가수A` 곡 셋의 값이 `A`, `B`, 빈 값 → 빈 값 그대로
  - `방탄소년단` 새 곡에 `name_roman`이 있음 → `BTS`가 붙고 `name_roman`은 그대로
  - 지운 곡은 건드리지 않는다. 두 번째 실행은 0.
  - `test_new_songs_are_committed_before_roman_fails`에 순서를 더한다: `fill_roman` 다음에 `fill_artist_en`.
- [ ] **Step 2:** `TEST_DATABASE_URL=… pytest tests/test_roman.py -v` → 새 테스트만 FAIL
- [ ] **Step 3: 구현.** SQL 하나(`insert … select … on conflict (song_info_id) do update set artist_en`). `print(f"가수 영어 이름을 옮긴 곡 {n}")`.
- [ ] **Step 4:** `pytest` → PASS
- [ ] **Step 5: Commit** `feat: 새 곡에 가수 영어 이름을 옮긴다`, 푸시, PR. 첫 실행이 채울 곡 수를 운영에서 읽기만으로 세어 PR에 적는다(옛 곡 중 빈 곳도 함께 채워진다).

### Task 4: 일본·중화권 가수의 영어 이름을 모은다

**Files:** Create `singsong-sample-sql/artist-en/`(레포 밖, `song-en`과 같은 방식): `export.sql`, `fetch.py`, `check.py`, `gen_sql.py`

- [ ] **Step 1: `export.sql`**(읽기만): 일본 가수는 `country = 'JPN'`, 가수 이름에 `[ぁ-んァ-ヶ一-龥]`이 있고 `[가-힣]`이 없는 곡 수 상위 300팀. 중화권은 `country`가 비고 한자가 있으며 한글·가나가 없는 가수 모두. 이름과 대표 제목 3개를 내보낸다.
- [ ] **Step 2: `fetch.py`**: 애플 검색으로 그 나라 이름(일본 `JP`/`ja_jp`, 중화권 `TW`/`zh_tw`)과 대표 제목이 맞는 곡을 찾고, 같은 `artistId`를 `US`/`en_us`로 다시 조회한다. 이름과 제목이 모두 맞고 영어 이름에 라틴 글자만 있을 때만 적는다. 결과 한 줄: `{"artist":"あいみょん","artist_en":"Aimyon","apple_id":…,"source":"apple|official|none","source_url":""}`. 요청 사이 3.2초를 쉬고 받은 것부터 이어서 할 수 있게 한다. 뒤에서 돌린다.
- [ ] **Step 3:** 애플에서 못 찾은 상위 30팀은 공식 사이트나 공식 유튜브의 표기로 채우고 `source_url`을 남긴다. 못 찾으면 `none`.
- [ ] **Step 4: `check.py --self-test`**: 한자·가나·한글이 든 영어 이름, 근거 없는 이름, 서로 다른 가수에 붙은 같은 영어 이름을 각각 잡는다. 실제 결과도 통과시킨다.
- [ ] **Step 5:** 무작위 50팀을 다른 출처로 다시 확인한다. 2팀 이상 틀리면 전체를 다시 본다.
- [ ] **Step 6: `gen_sql.py`**: `artist_en`이 빈 곡만 채우는 `load.sql`과 이번에 넣은 것만 비우는 `rollback.sql`. 로컬 DB에 넣고 되돌려 전과 같은지 본다.

### 내보내는 순서 (사용자 승인 뒤)

1. 서버(Task 1·2) 머지·배포 → 운영에서 `鄧紫棋`, `小幸運`, `ROSÉ`, `米津玄師`, `Lemon`, `spring day`, 한글 검색 확인
2. 채운 수와 50팀 확인 결과를 사용자에게 보이고 `load.sql` → `Aimyon`, `Utada Hikaru`, `Kenshi Yonezu` 확인, 일본어 앱 화면에 `あいみょん`이 그대로인지 확인
3. 크롤러(Task 3) 머지·배포

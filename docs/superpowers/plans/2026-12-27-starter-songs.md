# 대표곡과 웹 화면 (2/3) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** K-pop, 일본어, 중국어, 팝의 대표곡을 60곡씩 두고, 앱이 받을 주소와 웹 화면의 네 칸으로 보인다.

**Architecture:** 사람이 고른 순서를 표 `starter_song`에 둔다. 앱 주소와 웹 첫 화면이 같은 표를 읽는다. 표가 비면 앱 주소는 빈 목록을, 웹은 지금의 좋아요 순 목록을 보인다.

**Tech Stack:** Go + Gin + Postgres, 기존 html/template 화면

**Spec:** `docs/superpowers/specs/2026-12-27-traveler-songs-design.md` 1절, 6절. 앞 계획: `2026-12-27-traveler-search.md`(1/3).

## Global Constraints

- 종류는 `kpop`, `jpop`, `cpop`, `pop` 넷. 종류마다 60곡. 한 가수는 종류마다 4곡까지.
- MR·라이브·삭제된 곡은 보이지 않는다.
- `GET /api/v1/songs/starter?kinds=cpop,kpop`: 종류를 번갈아 준다. 모르는 종류는 400, 표가 비면 `[]`.
- 웹의 `?c=KOR|ENG|JPN`은 계속 되고 `?c=CHN`을 더한다.
- 표를 운영 DB에 먼저 만들고 서버를 배포한다. 운영 DB 쓰기, 머지, 배포, 곡 목록은 사용자 승인 뒤에만.

## Review Focus

- 표가 아직 없는데 서버가 먼저 나감: 웹 첫 화면은 좋아요 순으로 열린다(500이 아님) → Task 2
- 고른 곡이 나중에 지워짐: 그 곡만 빠지고 번갈아 놓는 순서는 이어진다 → Task 1
- 한 종류의 곡이 먼저 떨어짐: 남은 종류가 끝까지 나온다 → Task 1
- `?c=CHN` 링크로 왔는데 중국어 칸이 숨겨짐: 그 언어의 첫 칸이 열린다 → Task 2
- `kinds=kpop,kpop`: 같은 곡이 두 번 나오지 않는다 → Task 1

---

### Task 1: 표와 앱이 받을 주소

**Files:**
- Create: `internal/handler/starterSong.go`, `internal/handler/starterSong_test.go`, `docs/sql/2026-12-27-starter-songs.sql`
- Modify: `schema.sql`, `router/router.go:247`(songs 묶음), `docs/`(swagger)

**Interfaces:**
- Produces (표):

```sql
create table if not exists starter_song (
    kind varchar(4) not null,       -- kpop, jpop, cpop, pop
    position smallint not null,     -- 보이는 순서, 1부터
    song_info_id bigint not null unique,
    primary key (kind, position)
);
```

- Produces: `var starterKinds = []string{"kpop", "jpop", "cpop", "pop"}`
- Produces: `func starterIDs(ctx context.Context, db *sql.DB) (map[string][]int64, error)` — 종류마다 보일 수 있는 곡의 id를 순서대로. 곡이 없는 종류는 키가 없다. Task 2가 쓴다.
- Produces: `func StarterSongs(db *sql.DB) gin.HandlerFunc`, `GET /api/v1/songs/starter`, `AuthMiddleware`. `data`는 `[]StarterSong`(`V2ChartSong`을 품고 `Kind string json:"kind"`를 더함). `ranking`은 1부터 보이는 순서.

- [ ] **Step 1: 실패하는 테스트** `TestStarterSongs`. cpop 3곡(c1~c3), kpop 2곡(k1, k2), pop 3곡(MR, 라이브, 삭제된 곡).
  - `kinds=cpop,kpop` → c1, k1, c2, k2, c3. `ranking` 1~5, `kind`가 맞음, `songNumber`와 `artistName`이 채워짐
  - c1을 지우면 → c2, k1, c3, k2
  - `kinds=kpop,kpop` → k1, k2
  - `kinds=pop`, `kinds=jpop` → `[]`(null이 아님), 200
  - `kinds=`, 없음, `kinds=trot`, `kinds=kpop,trot` → 400
- [ ] **Step 2:** `go test ./internal/handler -run TestStarterSongs` → FAIL
- [ ] **Step 3: 구현.** 앨범과 멜론 주소 같은 칸은 `convertOldToNewV2`와 같은 함수(`CreateMelonLinkByMelonSongId`, `ExtractVideoID`, `TJVideoID`)로 채운다.
- [ ] **Step 4:** `go vet ./... && go test ./...` → PASS
- [ ] **Step 5: Commit** `feat(songs): 종류별 대표곡을 준다`

### Task 2: 웹 첫 화면의 네 칸

**Files:** Modify `internal/handler/singWeb.go:37,165-195`, `internal/handler/singSongs.go`. Test: `internal/handler/singWeb_test.go`

**Interfaces:**
- Consumes: `starterIDs`

- [ ] **Step 1: 실패하는 테스트** `TestSingHomeTabs`
  - 표가 비었을 때: 칸은 `K-pop`, `Pop`, `J-pop` 셋이고 목록은 지금과 같다. `?c=CHN`은 200이고 K-pop 칸이 켜진다. `?lang=ja`로 열면 J-pop 칸이 켜진다.
  - `drop table starter_song` 뒤에도 `/api/sing`은 200이고 칸이 셋이다.
  - 네 종류에 곡을 넣으면: 칸에 `中文歌`가 더해지고 마지막이다. `?c=CHN`은 cpop 곡을 고른 순서로 보인다.
  - 처음 여는 칸: `lang=ja` → J-pop, `lang=zh`와 `lang=zh-TW` → 中文歌, `lang=en`·`vi`·`th`·`id` → K-pop. `?lang=ja&c=KOR` → K-pop.
- [ ] **Step 2:** `go test ./internal/handler -run TestSing` → 새 테스트만 FAIL
- [ ] **Step 3: 구현.** 칸은 코드와 이름과 종류의 짝(`KOR`/`K-pop`/`kpop`, `ENG`/`Pop`/`pop`, `JPN`/`J-pop`/`jpop`, `CHN`/`中文歌`/`cpop`)으로 적는다. 대표곡이 있으면 `pickSing`으로, 없으면 `popularSing`으로 보인다. `starterIDs`가 실패하면 `webReport`로 남기고 빈 것으로 친다.
- [ ] **Step 4:** `go vet ./... && go test ./...` → PASS
- [ ] **Step 5:** 로컬 서버를 띄워 브라우저에서 네 칸을 휴대폰 폭 360으로 연다. 칸이 화면 밖으로 넘치지 않는지, 60곡에서 번호 크게 보기와 고르기가 되는지 본다.
- [ ] **Step 6: Commit** `feat(web): 중국어 노래 칸을 더하고 칸마다 대표곡을 보인다`, 푸시, PR.

### Task 3: 대표곡 240곡을 고른다

**Files:** Create `singsong-sample-sql/starter/`(레포 밖): `songs.tsv`(`kind`, `position`, `song_number`, 제목, 가수), `check.sql`, `gen_sql.py`

- [ ] **Step 1:** 운영 DB에서 읽기만으로 종류마다 후보를 뽑는다. 고르는 기준은 설계 1절 그대로: `kpop`은 아이돌과 해외에서 알려진 곡 중 공식 영어 제목이 있거나 원래 영어 제목인 곡, `jpop`은 일본 가수만(한국 가수의 일본어판 금지), `cpop`은 중화권 가수만(대만과 대륙을 섞음), `pop`은 노래방에서 많이 부르는 영어 노래.
- [ ] **Step 2:** 60곡씩 순서를 정한다. 처음 6곡이 첫 화면에 보이므로 종류마다 1~6번은 서로 다른 가수의 가장 알려진 곡으로 한다.
- [ ] **Step 3: `check.sql`**(읽기만): 종류마다 60곡, 번호 중복 없음, 모두 있는 곡, MR·라이브·삭제 없음, 가수마다 4곡 이하, 제목과 가수가 `songs.tsv`와 같음. 하나라도 어긋나면 그 줄을 보인다. 결과 0줄이 통과.
- [ ] **Step 4: `gen_sql.py`**: 한 트랜잭션에서 표를 비우고 넣는 `load.sql`. 240줄이 아니면 취소된다. `rollback.sql`은 표를 비운다. 로컬 DB에서 넣고 되돌려 본다.
- [ ] **Step 5:** 목록 전체를 사용자에게 보여 승인받는다.

### 내보내는 순서 (사용자 승인 뒤)

1. 운영 DB에 `docs/sql/2026-12-27-starter-songs.sql`
2. 서버 머지·배포 → `/api/sing`이 전과 같은지 확인
3. 승인받은 `load.sql` → `/api/sing?lang=zh-TW`, `?lang=ja`, `?lang=en`과 앱 주소 확인

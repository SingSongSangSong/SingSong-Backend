# 공개 보관함 + 앱 다듬기 설계 (2026-12-20)

레포: 백엔드 `SingSong-Backend`, 앱 `SingSong-Frontend`(main 08fcba3 기준으로 조사).

## 왜

사용자가 앱을 직접 써 보고 막힌 곳을 짚었다: "다른 곡 보기"를 눌러도 바뀌는 게 안 보이고, 보관함 이름 바꾸기를 못 찾았고, 탐색의 ✓·?가 무슨 뜻인지 모르겠고, 핫 트렌딩이 내 성별·나이로 안 열린다. 보관함 상세 아래가 비어 보여 "더 담을 곡"과 "비슷한 플리"를 채우고 싶고, 그 플리 후보에 **다른 사용자가 공개한 보관함**도 넣어 서로 구경하게 하고 싶다.

## 범위 — 두 묶음, A 먼저

- **묶음 A (앱만, 작은 일):** A1~A8. 서버 배포 없이 다음 스토어 빌드에 들어간다.
- **묶음 B (서버+앱, 프로젝트):** 공개 보관함·둘러보기·비슷한 플리·추천 반영. DB 칸 추가 → 서버 배포 → 앱 순서.

### 비목표
- 노래 특징 벡터(임베딩) 유사도. 공개 보관함이 적은 초반엔 태그·장르 겹침과 차이가 안 난다.
- 구독(예전 `/keep/:id/subscribe`), 팔로우, 프로필 화면.
- 보관함 이름 예시 칩(새 보관함 입력은 이미 이름을 받는다).

### 반목표 (이러면 실패)
- 사용자가 켜지 않은 보관함이 남에게 보이는 것. 기존 보관함은 전부 비공개로 시작한다.
- 신고·숨기기 없이 남이 쓴 이름을 노출하는 것(앱스토어 UGC 요건이기도 함).

## 묶음 A — 앱 다듬기

| # | 지금 | 바꿀 것 |
|---|---|---|
| A1 홈 "지금 부를 노래" 다른 곡 보기 | `mergeSingNow`가 보관곡(최대 10) → 추천 순서라 새 추천이 화면 밖에서 바뀜. 버튼은 `refetchSingNow()`로 실제로 새로 받아옴 | 추천을 보관곡보다 **앞에**. 새로 받아오면 가로 목록을 맨 앞(`scrollToOffset 0`)으로 |
| A2 보관함 이름 바꾸기 | 칩 **길게 누르기**로만 메뉴(이름 바꾸기·삭제)가 뜸 | 선택된 보관함 칩 줄 끝에 `⋯` 버튼 → 같은 메뉴. 길게 누르기도 유지. 묶음 B의 "공개하기/비공개로"도 이 메뉴에 들어간다 |
| A3 오늘 멤버 | `usePartyStore`가 메모리에만 있어 앱을 끄면 사라짐 | AsyncStorage에 저장하고 **다음 날 KST 새벽 6시**가 지나면 비움(자정에 비우면 노래방 도중에 사라짐). 저장 시각과 함께 저장 |
| A4 지도 문구 | "아직 평가가 없어요. 여기 가면 싱송을 켜 주세요" | "아직 평가가 없어요. 근처에서 앱을 켜면 평가할 수 있어요" (실제로 50m 안에서 평가를 물음, `KONO_RATE_M`) |
| A5 탐색 행 버튼 | `ExploreSongRow`에 기호만: `✓`(불렀어요) `?`(몰라요) | 홈 카드처럼 글자: **"✓ 불렀어요"**, **"몰라요"**. 여기에 **☆ 보관** 추가(누르면 기존 담기 흐름 — 보관함이 2개 이상이면 `KeepPickerSheet`) |
| A6 핫 트렌딩 성별 | `/v2/chart` 응답의 성별 = 로그인 계정 성별(애플 로그인은 비어 MIXED) | 앱에서 **취향의 `singGender`(골랐으면) → 없으면 계정 성별** 순으로 기본 탭 결정. 서버 airec의 `EffectiveSingGender`와 같은 규칙 |
| A7 핫 트렌딩 나이대 | 서버가 `ageGroup`을 주지만 `selectedAgeGroup`을 안 넣어 탭이 내 나이로 선택 안 됨(`HotTrendingV2`가 `currentAgeGroup`을 `''`로 시작) | 첫 로드 때 `selectedAgeGroup = ageGroup`. 사용자가 탭을 바꾸면 그대로 둠 |
| A8 보관함 상세 "어울리는 곡" | 서버가 20곡을 주는데 가로 카드로만 | **세로 목록 10곡** + "다른 곡 보기"(다음 10곡, 끝나면 처음으로). 행마다 담기 버튼 유지 |

## 묶음 B — 공개 보관함

### 사용자가 정한 것
- 보관함은 기본 **비공개**. 만들 때 "공개" 스위치, 만든 뒤 `⋯` 메뉴의 "공개하기/비공개로"로 바꾼다.
- 공개 보관함 카드에 **만든 사람 닉네임**을 보여준다.
- 보관함 화면 위에 탭 **[내 보관함 | 둘러보기]**. 둘러보기에서 남의 공개 보관함을 탐색한다.
- 내 보관함 상세 아래: "이 보관함에 어울리는 곡"(A8) 밑에 **"비슷한 플리"** 카드 — 공개된 이번 주 플리 + 남의 공개 보관함 중에서 고른다.
- 남의 보관함을 추천 재료로도 쓴다(D1): 비슷한 보관함을 가진 사람들이 많이 담은 곡을 "어울리는 곡"에 섞는다.
- 방식은 H1(새 공개 칸 + `/keep-lists` 아래 새 API).

### Approaches (고른 이유)
- **H1 (선택):** `keep_list.is_public` 추가, `/api/v1/keep-lists` 아래 새 API. 지금 보관함 API와 같은 모양이라 앱이 깔끔하고, 예전 코드에 묶이지 않는다.
- H2: 예전 스토리 API(`GET /api/v1/keep/story`) 재사용. 목록·좋아요·커서가 있지만 "비슷한 순"을 직접 쓴 SQL에 끼워야 하고 앱이 옛 응답 모양을 따라야 해서 결국 H1만큼 든다.
- 벡터 유사도: 비목표 참고.

### 데이터
백엔드 `schema.sql` + my-k8s-platform 차트 스키마 복사본 + 운영 DB 실행(이번 주 플리 때와 같은 절차).

```sql
alter table keep_list add column if not exists is_public boolean not null default false;
create index if not exists keep_list_public_idx on keep_list (updated_at desc) where is_public and deleted_at is null;
```
기존 행은 전부 `false` → 아무것도 새로 노출되지 않는다. sqlboiler 모델 재생성.

### 지금 있는 구멍 (같이 막음)
`GET /api/v1/keep/story`(`playlistStory.go GetKeepForStory`)가 곡 3개 이상인 **모든** 보관함을 닉네임과 함께 돌려준다. 지금 앱은 안 부르지만 토큰만 있으면 누구나 볼 수 있다. WHERE에 `kl.is_public` 한 줄 추가. `GET /api/v1/keep/:keepListId`(`GetSongsFromKeepInStory`)도 남의 비공개 보관함이면 404.

### API (모두 `AuthMiddleware`)
| 메서드·경로 | 하는 일 |
|---|---|
| `PATCH /api/v1/keep-lists/:id` | 기존 이름 바꾸기에 `isPublic`(선택) 추가. 본인 보관함만 |
| `POST /api/v1/keep-lists` | 만들 때 `isPublic`(선택, 기본 false) |
| `GET /api/v1/keep-lists` | 응답 항목에 `isPublic` 추가 |
| `GET /api/v1/keep-lists/public?sort=similar\|popular&cursor=&size=` | 둘러보기. 공개 + 곡 3개 이상 + 내 것 제외 + 내가 차단한 사람 제외. 항목: `keepListId, name, nickname, memberId, songCount, likes, liked, albums[4]` |
| `GET /api/v1/keep-lists/public/:id/songs` | 남의 공개 보관함 곡. 비공개·삭제·차단이면 404 |
| `POST /api/v1/keep/:keepListId/like` | 기존 좋아요 토글 재사용. 공개 아닌 보관함이면 404로 막는다 |
| `GET /api/v1/keep-lists/:id/recommend` | 기존 응답에 `playlists`(비슷한 플리 최대 2개) 추가, `songs`에 D1 곡 섞기 |

### "비슷한" 계산
- 보관함의 태그·장르 집합(airec `SimilarToSet`이 시드 곡에서 모으는 것과 같은 집계)을 만들고, 후보(공개 보관함, 공개된 이번 주 플리)의 집합과 겹침 점수로 정렬. 동점은 좋아요 → 최신(`created_at`; 좋아요 트리거가 `updated_at`을 바꾸므로 정렬·커서는 `created_at` 기준).
- 둘러보기 `sort=similar`의 기준은 **내 모든 보관함 곡**(최대 50곡). 내 곡이 없으면 인기순으로.
- 비슷한 플리 카드: 상위 2개, 겹침 0이면 최신 이번 주 플리 1개. 각 카드에 `kind: weekly|user`.
- D1: 비슷한 공개 보관함 상위 N개에 든 곡 중 이 보관함에 없고, 오늘 부른 곡·몰라요 곡이 아닌 곡을 담긴 횟수로 세서 "어울리는 곡" 20곡 중 최대 5곡을 채운다. 이유 문구 "비슷한 보관함에 많이 담긴 곡".

### 신고·숨기기
- 남의 보관함 상세 `⋯`: **신고하기**(커뮤니티 글 신고 화면 패턴 재사용) / **이 사람 숨기기**(기존 `/api/v1/blacklist` 추가 → 둘러보기·비슷한 플리·D1에서 빠짐).
- **신고 처리 (사용자 결정):** 신고하면 **신고한 사람에게서 바로 숨김**. **서로 다른 3명**이 신고하면 **자동으로 비공개**(`is_public = false`). 운영자 알림은 없음(필요해지면 나중에).
- 새 표와 API:
  ```sql
  create table if not exists keep_list_report (
      keep_list_id bigint not null references keep_list(keep_list_id),
      reporter_member_id bigint not null,
      reason varchar(255),
      created_at timestamptz not null default now(),
      primary key (keep_list_id, reporter_member_id)   -- 한 사람 한 번
  );
  ```
  `POST /api/v1/keep-lists/public/:id/report` `{reason}` → 한 트랜잭션에서 insert(중복은 무시) 후 신고자 수 ≥ 3이면 비공개로. 게스트 불가.
- 둘러보기·공개 곡 조회·비슷한 플리·D1 후보 쿼리는 모두 "내가 신고한 보관함"과 "내가 숨긴 사람"을 뺀다(공통 조건 한 곳).
- 자동 비공개가 된 주인이 다시 공개하면? 신고 기록은 남으므로 다음 신고 1건에 바로 다시 비공개가 된다. 주인에게 따로 알리지 않는다.

### 게스트 (Claude 판단)
게스트(provider `Anonymous`, 닉네임 "Anonymous")는 커뮤니티 글쓰기와 같은 규칙: **둘러보기·남의 보관함 보기·담기·숨기기는 가능**, **공개하기·좋아요·신고는 `rejectGuest`로 막음**. 앱은 게스트에게 공개 스위치 대신 "로그인하면 공개할 수 있어요"를 보여준다. 그래서 "by Anonymous" 카드는 생기지 않는다.

### 앱 화면
- 보관함 화면 상단 탭 [내 보관함 | 둘러보기].
- 둘러보기: 2열 카드(앨범 4장 · 이름 · `곡 수 ♥좋아요` · `by 닉네임`), 위에 정렬 토글 "나와 비슷한 순 / 인기순", 무한 스크롤.
- 남의 보관함 상세: 곡 목록(곡별 담기), 상단 **"통째로 담기"**(이번 주 플리 담기 `utils/playlist.ts`와 같은 방식 — 새 보관함으로, 슬롯 한도에 걸리면 기존 한도 시트), ♥ 좋아요, `⋯` 신고·숨기기.
- 새 보관함 시트(`KeepListNameSheet`)에 "공개" 스위치, 아래 한 줄 "공개하면 닉네임과 함께 다른 사람에게 보여요".
- 내 보관함 상세 하단: A8 세로 목록 → "비슷한 플리" 카드(누르면 이번 주 플리 상세 또는 남의 보관함 상세).

### 배포 순서
1. 운영 DB `alter table` + `keep_list_report` 생성 + my-k8s 스키마 복사본 → 2. 서버 배포(`/keep/story` 구멍도 이때 막힘) → 3. 앱. 옛 앱은 `isPublic`을 안 보내므로 모두 비공개 그대로.

## 빌더에게 맡기는 것
- 컴포넌트 나눔, 쿼리 세부, 페이지 크기(기본 20), 카드 스타일(기존 `designatedColor` 사용).
- 겹침 점수의 태그·장르 가중치.

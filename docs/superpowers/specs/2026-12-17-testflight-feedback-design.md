# TestFlight 피드백 8개: 추천 품질·홈·탐색 탭·보관함 여러 개

2026-12-17. 백엔드(SingSong-Backend)와 앱(SingSong-Frontend) 둘 다 바뀐다. 세 세션(㉮㉯㉰)이 나눠서 동시에 만든다.

## 왜

사용자가 iOS TestFlight(1.7.0)로 직접 써 보고 남긴 피드백이다. 앱의 쓰임새는 **"노래방에서 뭐 부를지 찾기"**다.
지금은 추천이 나에게 안 맞고(성별 무시, 기준 안 보임, "빅뱅 말고"를 못 알아들음), 화면 구성은 싱송생송의 트레이드마크인 장르를 아래에 묻어 두고, 홈과 겹치는 검색 탭을 따로 두고 있다.

사용자 원문 요지:
1. 지금 부를 노래가 남자/여자를 신경 안 쓰고, 기준도 모르겠고, 매번 같은지 새로운지 모르겠다. "남자인데 여자 노래를 어떻게 불러."
2. 장르별 노래가 너무 밑이다. 원래 싱송생송의 트레이드마크.
3. AI 검색에서 키보드로 칠 때 뭐라고 치는지 안 보인다.
4. "빅뱅 좋아하는데 빅뱅은 아닌 비슷한 분위기" → 빅뱅 노래가 대부분. 의미 해석을 제대로 하나?
5. "최근 댓글이 달린 노래"가 의미가 있나.
6·7. 홈에 검색창·HOT TRENDING·장르가 있으니, 검색 탭은 새로 부를 노래를 탐색하는 탭으로.
8. 보관함 여러 개 + 보관함별 추천.

## 목표

- 추천이 **내가 부를 수 있는 노래**(성별)를 주고, **왜 이 곡인지** 보이고, **열 때마다 바뀌는 것**이 느껴진다.
- AI 검색이 "X 말고", "X랑 비슷한"을 알아듣는다.
- 홈에서 장르가 위로 올라오고, 의미 없는 모듈이 빠진다.
- 검색 탭은 **"몇 곡 부르고 나서 '이제 뭐 부르지?' 할 때 여는 탭"**(사용자 답)인 **탐색 탭**이 된다.
- 보관함을 여러 개 만들고, 보관함마다 어울리는 곡을 추천받는다.
- "불렀어요" 기록을 넣는다. 사용자 말: 자주 쓰는 사람은 누를 테고 바로 부르러 간 사람은 안 누르겠지만, 어쩌다 누른 데이터라도 도움이 된다 → 기록이 없을 때도 탐색 탭이 동작해야 한다.

## 하지 않는 것

- 듣는 음악 연동(유튜브 뮤직 공개 플레이리스트 링크 → 보관함으로 가져오기). 사용자가 원했지만 보관함 여러 개가 먼저 있어야 해서 **다음 단계**로 따로 설계한다. 멜론은 공식 API가 없고 robots로 막혀 있으며, 애플 뮤직은 iOS·구독자 한정이라 후순위.
- 보관함 공유·좋아요·구독(옛 `keep_list_like`·`keep_list_subscribe` 표와 story API는 손대지 않음).
- "최근 댓글 달린 노래" 서버 API 삭제(옛 앱 버전이 부름 — 앱에서만 뺀다).
- 임베딩 속도 올리기(사용자 결정: 천천히, 인기곡 순).

## 실패로 보는 것

- 남자 노래를 고른 사람에게 여자 가수 곡이 지금 부를 노래·탐색 탭에 나온다.
- "빅뱅 말고 비슷한"에 빅뱅 곡이 하나라도 나온다.
- 보관함을 여러 개로 바꾼 뒤 **옛 버전 앱**(스토어의 안드로이드 1.6/1.7, iOS 1.7)의 보관·보관 해제·보관함 보기가 깨진다.
- 탐색 탭이 데이터가 없는 새 사용자에게 빈 화면을 보여 준다.
- 홈이나 탐색 탭 여는 게 눈에 띄게 느려진다.

## 현재 상태(확인한 것)

- **지금 부를 노래** `GET /api/v1/recommend/sing-now`(`internal/handler/singNow.go`): 저장된 취향 태그(최대 3개)만으로 `airec.RecommendTags` → 20곡. 가수 성별 조건 없음. `Rand`로 섞기는 이미 함(12-14 설계) — 화면에 기준이 안 보여서 같은 목록처럼 느껴짐.
- **취향** `member_preference(member_id, vocal_range, prefer_easy, tags text[])`, `GET/PUT /api/v1/member/preference`. 앱 `PreferenceSheet`(AI 검색 화면·홈·설정에서 씀).
- **행동 기록** `member_action(member_id, gender, birthyear, song_info_id, action_type, action_score)`: `CLICK` 0.5, `KEEP` 2, `REVIEW_*` 3 — "불렀다"는 없음.
- **개인 취향 벡터** `airec.personalVector`: 최근 행동 100개의 임베딩 가중 평균. **`u.anonymous()`(성별 또는 출생연도 없음)이면 건너뜀** → 애플 로그인·게스트는 행동 기반 취향을 전혀 못 받음.
- **임베딩**: `song_embedding` 약 7,500곡(인기곡 순으로 하루 ~1,000곡씩 늘어남). 임베딩 없는 곡은 의미 후보에 못 들어감.
- **AI 검색 해석** `airec.Query`: `Artists`는 "원하는 가수" 하나뿐, 뺄 가수 칸이 없음. 가수를 이름으로 말하면 `Select`의 가수 분산 제한(cap)도 풀림(`uncapped = q.Artists`) → "빅뱅 말고"에서 빅뱅이 목록을 채움. "곡과 비슷한"(`q.Songs` → `addSeedCandidates`, 씨앗 곡 임베딩 근처)은 이미 있음.
- **AI 검색 입력창**(앱 `AiLlmScreen` + `SearchKeyboard`): 화면 맨 아래 `absolute` 고정, `KeyboardAvoidingView` 없음. 안드로이드는 `adjustResize`라 괜찮고 iOS에서 키보드가 덮음(코드로 추정, 시뮬레이터 확인 전).
- **홈 순서**(앱 `HomeScreen`): 검색창 → `SingNowModule` → `HotTrendingModule` → `LatestCommentModule`(댓글 띠) → `TaglistModule`(장르 태그) → `LlmModule` → `NewSongModule` → `RecentCommentSongModule`.
- **검색 탭**(앱 `SearchScreen`): 검색창(→ `SearchFocusScreen`), 최근 검색어, `ExploreTagList`. 홈과 겹침.
- **보관함**: `keep_list`는 이미 `member_id`당 여러 줄이 가능한 구조. 그러나 서버는 곳곳에서 `KeepLists(member_id).One()`(순서 없음, 일부는 `deleted_at` 조건도 없음)으로 **회원당 하나**라고 가정: `playlist.go`(추가·삭제·조회), `playlistV2.go`, `searchV2.go` 4곳. 보관 여부(`isKeep`)는 `songInfo.go`·`newSong.go`·`songsByTag.go`에서 회원의 모든 `keep_list`를 봄. 가입 때 `CreatePlaylist(… "의 플레이리스트")`로 하나 만든다. 앱은 `v1/keep`(POST/DELETE `songId` 배열), `v2/keep`(커서 목록), `v1/recent/keep`을 씀.

## 접근(고른 것과 이유)

1. 묶음 넷(A 입력창·B 추천·C 홈과 탭·D 보관함)을 네 세션으로 — 탐색 탭과 보관함별 추천이 둘 다 "곡 여러 개와 비슷한 곡"을 각자 만들고 보관함 API를 서로 기다린다.
2. 서버 한 세션·앱 한 세션 — 충돌은 없지만 앱이 서버를 기다려 사실상 순서대로.
3. **세 세션(고름)**: ㉮ 앱 빠른 수정, ㉯ 추천 품질, ㉰ 보관함 여러 개 + 탐색 탭 + 불렀어요. "비슷한 곡 찾기"를 ㉰ 한 곳에서 만들어 탐색 탭과 보관함 추천이 같이 쓴다.

사용자가 "ㄱㄱ"로 맡겨 Claude가 3을 골랐다.

## 설계

### ㉮ 앱 빠른 수정 (앱만)

- **③ iOS 입력창**: `AiLlmScreen` 아래 입력 영역이 iOS 키보드 위로 올라오게 한다(`KeyboardAvoidingView` behavior `padding` 또는 키보드 높이만큼 `bottom` 조정 — 빌더 판단). 같은 `SearchKeyboard`/아래 고정 패턴을 쓰는 다른 화면이 있으면 같이 고친다. **iOS 시뮬레이터에서 글자가 보이는 것을 눈으로 확인**한다(안드로이드 회귀도 확인).
- **② 홈 순서**: 검색창 → 지금 부를 노래 → **장르 태그(`TaglistModule`)** → HOT TRENDING → AI 검색(`LlmModule`) → 댓글 띠(`LatestCommentModule`) → 신곡.
- **⑤** `RecentCommentSongModule`을 홈에서 뺀다(컴포넌트·API 함수는 다른 곳에서 안 쓰면 지움; 서버 API는 그대로).
- 검색 탭 자체는 ㉰가 바꾼다(㉮는 `SearchScreen`·탭 내비게이션을 건드리지 않음).

### ㉯ 추천 품질 (서버 + 앱 취향 시트·지금 부를 노래 모듈)

**서버**
- **부를 노래 성별**: `member_preference`에 `sing_gender varchar(10)`(`male`|`female`|`any`|NULL) 추가. 추가 SQL `docs/sql/2026-12-17-sing-gender.sql`(`add column if not exists`, 두 번 돌려도 안전). `schema.sql`·my-k8s schema 사본도 맞춤. **운영 SQL은 이미지 배포 전에**(이미지가 먼저 뜨면 취향 API와 AI 검색이 500).
  - `GET/PUT /api/v1/member/preference`에 `singGender` 추가. 허용 값 외 400. 안 보내면 기존 값 유지(옛 앱이 지우지 않게).
  - GET에서 `sing_gender`가 NULL이고 토큰 성별이 `MALE`/`FEMALE`이면 그 값을 **기본값으로 응답**(저장은 안 함, 앱이 미리 선택해 보여 주는 용도).
  - `airec.Pref`에 `SingGender`. 열 이름 `sing_gender`·JSON `singGender`·`Pref.SingGender`는 ㉰도 쓰는 **약속**이다.
- **성별을 안 골랐을 때**(빌더 확인 뒤 Claude 판단): 대부분은 시트를 안 연다. 그래서 필터에 쓰는 값 = 저장된 `sing_gender`, 없으면 토큰 성별(`MALE`/`FEMALE`). 둘 다 없으면(애플 로그인·게스트) 필터 없음. preference 응답에 `singGenderChosen`(저장 여부)을 따로 줘서, 앱이 "골랐음"과 "계정 성별로 채움"을 구분한다.
- **지금 부를 노래에 성별 적용**: 위 값이 `male`/`female`이면 후보에서 `artist_gender`가 반대인 곡을 뺀다. 혼성은 남긴다. 성별 모름(NULL·"알 수 없음")은 필터가 켜져 있으면 **뺀다**(사용자 결정 2026-12-17: "빼고 채우기"). 빠지는 곡은 ㉱가 성별을 채워서 되살린다. AI 검색에서는 문장에 성별이 없을 때만 같은 성별 곡에 작은 가산점(빌더가 크기 결정 — 결과를 뒤엎지 않을 정도).
- **기준 줄**: `SingNowResponse`에 `basis` 문자열 추가. 예: `"발라드·이별 · 남자 노래 · 보관한 곡 포함"`. 앱은 이걸 그대로 보여 준다.
- **"다른 곡 보기"**: 이미 매번 섞으므로 서버 변경 없음. 앱이 다시 부르면 된다. (빌더 판단: 바로 직전에 보인 곡을 피하고 싶으면 `exclude` 쿼리 파라미터 — 필수 아님.)
- **애플 로그인·게스트도 개인 취향**: `personalVector`가 `anonymous()`를 이유로 건너뛰지 않게 한다(행동 3개 이상이면 계산). 또래 집단 점수(`GroupActions`, 성별·출생연도 필요)는 지금처럼 익명이면 건너뜀.
- **④ "말고"·"비슷한"**: `Query`에 `ExcludeArtists []string`, `LikeArtists []string` 추가. Gemini 스키마·시스템 문장에 "빼 달라는 가수는 exclude_artists, '~같은/~스타일/~분위기'로 기준만 삼는 가수는 like_artists, 그 가수 노래를 원하면 artists" 규칙을 넣는다. 규칙 대체 경로(`fallback.go`)는 "말고/빼고/제외/아닌" 앞의 가수 이름을 `ExcludeArtists`로.
  - `ExcludeArtists`: 그 가수 곡을 후보에서 모두 뺀다(`resolveArtists`로 정규화한 이름과 `artist_name` 일치).
  - `LikeArtists`: 그 가수 인기곡 상위 몇 곡의 임베딩 평균을 씨앗으로 의미 후보를 뽑는다(`addSeedCandidates`와 같은 방식). **cap은 풀지 않는다**(`uncapped`는 `Artists`만). 그 가수 곡에 임베딩이 하나도 없으면(임베딩은 인기곡 8천여 곡뿐) 그 가수 곡들의 가장 흔한 장르·가수 성별을 조건으로 대신 쓴다 — ㉯ 안에서 직접 구현(㉰ 코드를 기다리지 않음, Claude 판단).
  - "빅뱅 좋아하는데 빅뱅은 아닌 비슷한 분위기" → `LikeArtists=[빅뱅]`, `ExcludeArtists=[빅뱅]`이 나와야 한다. 이 문장을 포함한 평가 문장 몇 개를 `airec` 테스트(Gemini 응답 고정)와 `song-desc/eval`(비공개 폴더)에 추가.
- 캐시: `ParseCached`의 Redis 키는 문장 해시라 스키마가 바뀌면 옛 해석이 24시간 남는다 → 키 접두어를 바꾼다(`airec:q2:`).

**앱**
- `PreferenceSheet`에 **"주로 부르는 노래: 남자 노래 / 여자 노래 / 상관없음"** 한 줄(맨 위). 서버가 준 기본값을 미리 선택. 저장하면 `PUT preference` → 지금 부를 노래 다시 부름.
- `SingNowModule` 머리글 아래 `basis` 한 줄 + **"다른 곡 보기"** 버튼(다시 부름). 성별을 아직 안 골랐으면 기준 줄 대신 "남자/여자 노래 고르기" 링크로 시트를 연다.
- `HomeScreen`은 ㉮ 몫이다(필요하면 props 추가만, 순서는 건드리지 않음).

### ㉰ 보관함 여러 개 + 탐색 탭 + 불렀어요 (서버 + 앱)

**서버: 보관함 여러 개**
- **기본 보관함** = 회원의 `deleted_at is null`인 `keep_list` 중 `keep_list_id`가 가장 작은 것. 없으면 만든다. `.One()`으로 보관함을 고르는 곳(`playlist.go`·`playlistV2.go`·`searchV2.go` 4곳·`refreshRecommendation.go`)을 모두 이 함수 하나로 바꾼다 → 옛 앱의 `v1/keep`·`v2/keep`은 기본 보관함에 대해 지금처럼 동작.
- 보관 여부(`isKeep`)는 지금처럼 **어느 보관함이든** 들어 있으면 true. 단 `keep_list.deleted_at is null` 조건을 빠진 곳에 넣는다.
- 옛 앱의 보관 해제(`DELETE v1/keep`)는 기본 보관함에서만 뺀다(다른 보관함에도 있으면 하트가 계속 켜져 보일 수 있음 — 옛 앱 사용자는 보관함을 하나만 갖고 있으므로 실제로는 생기지 않는다).
- 새 API(경로 이름은 빌더 판단, 예: `/api/v3/keep-lists`):
  - 목록: 내 보관함들(id, 이름, 곡 수, 대표 표지 몇 개, 기본 여부).
  - 만들기(이름 1~20자), 이름 바꾸기, 지우기(기본 보관함은 못 지움, 곡은 soft delete).
  - 보관함의 곡 목록(커서, 기존 `v2/keep` 응답 모양 재사용), 곡 넣기·빼기(`keepListId` 지정, 여러 보관함에 동시 가능).
  - 곡 하나가 들어 있는 보관함 id 목록(보관함 고르기 창에서 체크 표시용).
  - 남의 보관함 id를 넣으면 404(회원 확인 필수).
  - 회원당 보관함 최대 개수(예: 30)·보관함당 곡 수 상한은 빌더 판단.
- 가입 때 만드는 이름 "○○의 플레이리스트"는 그대로 둔다(앱이 기본 보관함을 "기본"으로 보여 줄지는 앱 판단 — 서버 이름은 안 바꿈).

**서버: 불렀어요**
- `member_action`에 `action_type = 'SING'`, `action_score = 3`. 새 API: 불렀어요 / 취소(취소는 그 행동 줄 soft delete). 같은 곡을 6시간 안에 두 번 누르면 하나로 본다.
- "오늘 부른 곡" = 최근 6시간 안의 `SING`(Claude 제안: 노래방 한 번 가는 시간).
- `personalVector`는 `member_action`을 그대로 읽으므로 `SING`도 자동으로 취향에 들어간다(점수 3).

**서버: 비슷한 곡 찾기(공유 함수)**
- `airec`에 새 파일(`similar.go`)로 `SimilarToSet(ctx, Deps, User, seedIDs, exclude, n)`: 씨앗 곡들(임베딩 있는 것만) 임베딩 평균 → HNSW 근처 후보 → 기존 `scorePool`/`Select`(가수 분산·섞기·이유)로 n곡. 씨앗·exclude 곡은 결과에서 뺀다. `sing_gender` 필터는 ㉯의 `Pref.SingGender`를 읽어 적용.
- 씨앗에 임베딩이 하나도 없으면 씨앗 곡들의 장르·태그·가수 성별로 조건 후보를 대신 쓴다(빈 결과 금지).
- **탐색 API** `GET /api/v1/explore`(한 번에 묶어서):
  - `sungToday`: 오늘 부른 곡 목록.
  - `next`: "이어서 부르기 좋은 곡" — 씨앗 = 오늘 부른 곡, 없으면 최근 행동(누르기·보관) 상위 10곡, 그것도 없으면 취향 태그 추천(`RecommendTags`), 그것도 없으면 인기곡. `seedKind`(`sung`|`recent`|`taste`|`popular`)로 어느 씨앗을 썼는지 알려 준다(앱 문구용). 오늘 부른 곡은 결과에서 뺀다.
  - `keepLists`: 곡이 3곡 이상인 보관함마다(최대 5개) 그 보관함과 비슷한 곡 10곡.
  - 각 곡: `songInfoId, songNumber, songName, singerName, album, isKeep, isSungToday, reasons`(지금 부를 노래 응답과 같은 모양).
- **보관함별 추천 API**: 보관함 하나에 대해 20곡(보관함 화면용). `SimilarToSet` 재사용.
- 속도: 탐색 API는 1초 안팎을 목표로 한다. 넘으면 보관함 줄 수를 줄이거나 Redis에 짧게 캐시(빌더 판단).

**앱**
- **검색 탭 → 탐색 탭**: 탭 이름 "탐색", 아이콘은 기존 아이콘 세트에서 고름. `SearchScreen` 내용을 탐색 화면으로 바꾼다. 위에서부터:
  1. 오늘 부른 곡 칩(없으면 "노래방에서 부른 곡에 '불렀어요'를 누르면 다음 곡을 더 잘 골라 드려요" 안내)
  2. 이어서 부르기 좋은 곡(가로 카드, 번호 크게 — 지금 부를 노래 카드 재사용, 카드에 "불렀어요" 체크). 머리글 문구는 `seedKind`에 맞춰 바꿈.
  3. 보관함별 "○○와 비슷한 곡" 줄들
  4. 맨 아래 기존 `ExploreTagList`(장르 탐색)는 남긴다.
  - 검색 화면(`SearchFocusScreen`)으로 가는 길은 홈 검색창이 맡는다. 탐색 탭 머리글 오른쪽에 돋보기 아이콘 하나는 둔다(빌더 판단).
- **불렀어요 버튼**: 곡 상세(`SongInfo2`)와 탐색 탭 카드. 누르면 체크 상태로 바뀌고 다시 누르면 취소.
- **보관함 여러 개**:
  - 보관함 탭: 위에 보관함 목록(가로 칩 또는 목록 — 빌더 판단), 고른 보관함의 곡, 맨 아래 "이 보관함에 어울리는 곡".
  - 만들기·이름 바꾸기·지우기.
  - 앱에서 보관을 부르는 곳은 10곳쯤이다(`SongInfo2`·`SongRelated`·`useAiLlmResult`·`useKeepEdit`·`useKeepSongAddition`·`useSong`·`useNewSong`·`WorldcupResultScreen`·`SearchFocusScreen` 등 — `git grep postKeep\|deleteKeep`로 전부 찾는다). 보관함 화면 안의 편집·곡 추가는 **지금 고른 보관함**에 대해 동작해야 한다(기본 보관함 아님).
  - 곡 상세·AI 결과·관련 곡 등 바깥의 보관 버튼: 보관함이 하나뿐이면 지금처럼 바로 넣기. 둘 이상이면 보관함 고르기 시트(여러 개 체크, 마지막에 고른 보관함 미리 체크, "새 보관함" 버튼).
- `HomeScreen`·`PreferenceSheet`·`SingNowModule`은 건드리지 않는다(㉮·㉯ 몫). 카드 컴포넌트를 재사용하다 수정이 필요하면 새 props만 추가.

## 운영 데이터 확인(2026-12-17, 읽기 전용)

- 보관함이 두 개 이상인 회원: 0명(지운 것 포함해도 0) → 기본 보관함 규칙을 바꿔도 옛 앱에서 곡이 사라지는 사람 없음. 합치기 SQL 불필요.
- `artist_gender`: 전체 73,479곡 중 NULL 41,039 · 남성 21,415 · 여성 9,661 · 혼성 945 · 알 수 없음 419. **임베딩 있는 8,326곡 중 NULL이 3,335곡(40%)**. 같은 가수의 다른 곡에서 성별을 옮겨 채우면 그중 1,503곡이 채워지고, 남는 가수는 1,331명.

### ㉱ 가수 성별 채우기 (데이터만, 코드 변경 없음)

사용자 결정: 성별 모름은 필터에서 빼고, 성별을 채운다.
- 1단계 SQL: 성별 NULL인 곡에 같은 가수(`artist_name` 정확히 일치)의 다른 곡 성별을 옮긴다. 그 가수 곡들의 성별이 하나로 일치할 때만(여러 값이면 건너뜀 — 161곡). 임베딩 곡 기준 1,503곡.
- 2단계: 남은 가수(임베딩 곡 기준 1,331명, 그다음 나머지)를 Claude가 남성/여성/혼성/모름으로 분류 — 곡 소개 만들 때처럼 묶음으로, 비공개 폴더 `~/Downloads/프로젝트/singsong-sample-sql/`에 작업 파일. 확실하지 않으면 "모름"으로 두고 지어내지 않는다. 무작위 표본 검사 필수.
- 출력: `update` SQL + `rollback` SQL(백업 표), 로컬 시험 후 운영 실행(Claude가 `kubectl exec pg-cluster-2 psql` 가능 — 사용자 확인 후).
- 크롤러가 나중에 같은 곡의 성별을 채울 때 덮어쓰기 충돌이 없는지 확인(멜론 작업이 `artist_gender`를 쓰는지 보고, 쓴다면 NULL일 때만 쓰는지).

## 세션 나누기와 순서

| 세션 | 레포 | 건드리는 곳 | 머지 순서 |
|---|---|---|---|
| ㉮ 앱 빠른 수정 | 앱 | `AiLlmScreen`·`SearchKeyboard`·`HomeScreen` | 언제든 |
| ㉯ 추천 품질 | 서버 + 앱 | `internal/airec` 기존 파일, `singNow.go`, `memberPreference.go`, `schema.sql`, `docs/sql`; 앱 `PreferenceSheet`·`SingNowModule`·preference API | 서버 먼저 |
| ㉱ 가수 성별 채우기 | 운영 DB 데이터 | `song_info.artist_gender`(SQL만) | 언제든, ㉯ 배포 전이 좋음 |
| ㉰ 보관함·탐색·불렀어요 | 서버 + 앱 | `playlist*.go`·`searchV2.go`·새 handler·`airec/similar.go`, `router.go`; 앱 탭·`SearchScreen`·보관함 화면·`SongInfo2`·keep API | ㉯ 서버 머지 뒤 rebase |

- 각 세션은 자기 서버 worktree와 자기 앱 worktree(`git worktree add`, 앱 `origin/main`에서 새 브랜치)를 쓴다. iOS 시뮬레이터 빌드가 필요한 ㉮는 앱 worktree를 `~/dev/` 아래에 만든다(`~/Downloads` 안에서는 Xcode 빌드 도우미가 파일을 못 읽음; pod install은 `LANG=en_US.UTF-8 LC_ALL=en_US.UTF-8`).
- ㉯와 ㉰는 `airec`·`router.go`를 둘 다 건드린다. ㉰는 `airec` 기존 파일을 고치지 않고 새 파일에 넣고, `Pref.SingGender`는 ㉯ 서버 머지 뒤 rebase해서 연결한다(그 전에는 성별 필터 자리만 두고 테스트는 필드가 없으면 건너뜀).
- 머지는 사용자가 "머지해"라고 할 때만. PR까지가 각 세션의 끝. 배포 순서: 운영 SQL(㉯ `sing_gender`) → 서버 이미지 → my-k8s schema 사본·태그 → 앱 출시(안드로이드·iOS 같이, iOS 빌드 번호 31 이상).

## 제약

- 공개 레포: 비밀값·운영 데이터 없음. 사용자 AI 검색 문장은 기록하지 않는다(평가 문장은 만든 예문만).
- 새 의존성 추가 없음.
- 옛 앱 호환: 기존 API 응답 모양·동작을 바꾸지 않는다(새 필드 추가만).
- 테스트: 서버는 기존 pg 테스트 방식(로컬 docker `singsong-pgvector` 55435, redis 56379), 앱은 jest·tsc. ㉮ 입력창은 시뮬레이터 확인 필수.

## 빌더에게 맡기는 것

- 카드·칩·시트 모양, 문구 세부.
- 성별 가산점 크기, 탐색 API 캐시 여부, 보관함 개수·곡 수 상한.
- 새 API 경로 이름(위 이름은 예시).
- iOS 키보드 처리 방식.

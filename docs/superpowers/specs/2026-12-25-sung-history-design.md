# 부른 노래 기록과 내 키

2026-12-25 사용자 승인("이대로 만들어"). "(내 판단)"은 Claude가 채운 것.

## 왜
24명이 "불렀어요"를 눌렀지만 다시 볼 화면이 없다. 코노에서 "지난번에 뭐 불렀지, 키 몇이었지"를 앱에서 바로 찾게 한다.

## 무엇을
- 보관함 탭: 내 보관함 | **부른 노래** | 둘러보기. 날짜별로 묶어 최근 것부터. 이미 쌓인 기록도 보인다.
- **부른 곡 한 번에 적기**: 보관함 곡이 먼저 나오고, 검색해서도 고른다. 한 번에 50곡까지(내 판단).
- **내 키**: 곡마다 하나, -6~+6, 0은 "원키". 부른 노래 탭과 곡 상세에 보이고 나만 본다.
- 기록은 언제든 한 줄씩 지운다. 곡 상세의 "불렀어요" 끄기는 지금처럼 6시간 안의 것만.
- 게스트도 쓴다(게스트도 회원 행이 있다).
- 하루는 새벽 6시에 바뀐다(내 판단: 자정 넘어 부른 곡이 전날과 갈라지지 않게. 코노 방이 끝나는 시각과 같다).
- 안 하는 것: 통계, 공유, 날짜 고르기(적은 날로 기록된다).

## 방식
1. **보관함에 탭을 넣고 `member_action`의 SING을 그대로 읽는다** ← 선택. 새 기록 표가 필요 없고 과거 기록이 바로 보인다.
2. 설정 안에 화면을 둔다. 눈에 안 띈다.
3. "부른 노래" 보관함에 자동으로 담는다. 날짜와 횟수가 안 남고 보관함 칸을 쓴다.

## 서버
- 표 `member_song_key(member_id, song_info_id, song_key -6..6, updated_at)`. 배포 전에 운영 DB에 먼저 만든다. 탈퇴하면 지운다.
- `GET /v1/songs/sung` 최근 500개: ExploreSong + `sungId`, `sungOn`("2026-12-25"), `myKey`(없으면 null)
- `POST /v1/songs/sung {songIds}` → `{added}`. 6시간 안에 이미 적은 곡과 없는 곡은 건너뛴다. 1~50곡이 아니면 400
- `DELETE /v1/songs/sung/:sungId` 내 것만. 없어도 200
- `PUT /v1/songs/:songId/my-key {key}` null이면 지운다. 범위 밖이면 400, 없는 곡이면 404
- `GET /v1/songs/:songId`에 `myKey`. 읽기에 실패해도 상세는 그대로 준다(옛 앱도 쓰는 주소).

## 작업
1. 서버: `internal/handler/sungHistory.go`, `sungHistory_test.go`, `songInfo.go`, `member.go`, `schema.sql`, `router.go`
2. 앱: `api/sung-api.ts`, `MyKeyButton`(칩+고르는 창), `SungSongs`(탭 내용), `KeepScreen`, `SongInfo2`, `useSing`·`SongPickScreen`의 새로고침
3. 앱: `SungAdditionScreen`(한 번에 적기)과 내비게이션
4. 확인할 것: 자정~새벽 6시 날짜, 같은 곡을 다른 날 부른 기록, 남의 기록 지우기, 키 0과 "안 적음" 구분, 빈 화면, 옛 서버(`myKey` 없음), 탈퇴

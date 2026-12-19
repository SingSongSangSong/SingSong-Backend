-- 2026-12-28 공개: 송년회 마지막 곡 (12곡)
-- 운영 DB 실행: 사용자가 "넣어"라고 한 뒤. 새 표 두 개에만 insert, 한 트랜잭션.
begin;
with p as (
  insert into weekly_playlist (title, description, publish_on)
  values ('송년회 마지막 곡', '한 해 마무리, 다 같이 떼창', '2026-12-28')
  returning weekly_playlist_id
)
insert into weekly_playlist_song (weekly_playlist_id, song_info_id, position)
select p.weekly_playlist_id, s.id, s.pos
from p, (values
  (68144, 1), -- 한 페이지가 될 수 있게 – 데이식스 (TJ 91725)
  (87304, 2), -- 걱정말아요 그대(응답하라1988 OST) – 이적 (TJ 45592)
  (69725, 3), -- Last Dance – 빅뱅 (TJ 48351)
  (57510, 4), -- 다시 만난 세계 – 소녀시대 (TJ 18470)
  (82489, 5), -- Welcome to the Show – 데이식스 (TJ 86288)
  (64704, 6), -- HAPPY – 데이식스 (TJ 86291)
  (101407, 7), -- Life Goes On – 방탄소년단 (TJ 75975)
  (90705, 8), -- 촛불 하나 – god (TJ 9247)
  (74967, 9), -- 감사 – 김동률 (TJ 17468)
  (104851, 10), -- Don't Look Back In Anger – Oasis (TJ 20456)
  (53488, 11), -- 혜화동(혹은 쌍문동)(응답하라1988 OST) – 박보람 (TJ 45708)
  (83151, 12) -- 우리의 계절(My Youth) – NCT DREAM (TJ 83324)
) s(id, pos);
commit;

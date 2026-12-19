-- 2027-01-04 공개: 새해 첫 노래방은 신나게 (12곡)
-- 운영 DB 실행: 사용자가 "넣어"라고 한 뒤. 새 표 두 개에만 insert, 한 트랜잭션.
begin;
with p as (
  insert into weekly_playlist (title, description, publish_on)
  values ('새해 첫 노래방은 신나게', '새해 첫 곡부터 분위기 띄우기', '2027-01-04')
  returning weekly_playlist_id
)
insert into weekly_playlist_song (weekly_playlist_id, song_info_id, position)
select p.weekly_playlist_id, s.id, s.pos
from p, (values
  (92622, 1), -- Celebrity – IU (TJ 76345)
  (86630, 2), -- 롤린(Rollin') – 브레이브걸스 (TJ 48824)
  (87623, 3), -- 뱅뱅뱅 (Bang Bang Bang) – 빅뱅 (TJ 29337)
  (48539, 4), -- Hype boy – NewJeans (TJ 82072)
  (64199, 5), -- APT. – 로제(ROSE),Bruno Mars (TJ 43681)
  (47718, 6), -- Super Shy – NewJeans (TJ 84091)
  (82444, 7), -- Magnetic – 아일릿(ILLIT) (TJ 86362)
  (92277, 8), -- I AM – IVE(아이브) (TJ 83434)
  (50200, 9), -- Dynamite – 방탄소년단 (TJ 75520)
  (68819, 10), -- Way Back Home – 숀(SHAUN) (TJ 98188)
  (71158, 11), -- 아모르 파티 – 김연자 (TJ 37173)
  (56847, 12) -- 붉은 노을 – 빅뱅 (TJ 30399)
) s(id, pos);
commit;

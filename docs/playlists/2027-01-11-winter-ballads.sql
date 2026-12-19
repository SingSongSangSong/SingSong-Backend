-- 2027-01-11 공개: 추운 날엔 겨울 발라드 (12곡)
-- 운영 DB 실행: 사용자가 "넣어"라고 한 뒤. 새 표 두 개에만 insert, 한 트랜잭션.
begin;
with p as (
  insert into weekly_playlist (title, description, publish_on)
  values ('추운 날엔 겨울 발라드', '창밖에 눈 올 때 부르기 좋은', '2027-01-11')
  returning weekly_playlist_id
)
insert into weekly_playlist_song (weekly_playlist_id, song_info_id, position)
select p.weekly_playlist_id, s.id, s.pos
from p, (values
  (52516, 1), -- 첫눈처럼 너에게 가겠다(도깨비OST) – 에일리 (TJ 48470)
  (51782, 2), -- 눈사람 – 정승환 (TJ 97309)
  (49064, 3), -- 겨울잠 – IU (TJ 80967)
  (52524, 4), -- 첫 눈(도깨비OST) – 정준일 (TJ 48430)
  (94440, 5), -- 사월의 눈 – 허각 (TJ 39897)
  (51911, 6), -- 겨울소리 – 박효신 (TJ 97097)
  (54361, 7), -- 코끝에 겨울 – 어반자카파 (TJ 37720)
  (75314, 8), -- 흰눈 – 이루 (TJ 16786)
  (86793, 9), -- 그 겨울 – 정승환 (TJ 48278)
  (87982, 10), -- 야생화 – 박효신 (TJ 38263)
  (93010, 11), -- WINTER FLOWER – 윤하(Feat.RM) (TJ 54833)
  (70672, 12) -- December, 2014 (The Winter's Tale) – EXO (TJ 39519)
) s(id, pos);
commit;

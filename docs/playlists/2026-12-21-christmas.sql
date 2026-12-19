-- 2026-12-21 공개: 크리스마스에 부를 노래 (12곡)
-- 운영 DB 실행: 사용자가 "넣어"라고 한 뒤. 새 표 두 개에만 insert, 한 트랜잭션.
begin;
with p as (
  insert into weekly_playlist (title, description, publish_on)
  values ('크리스마스에 부를 노래', '산타 모자 쓰고 다 같이 부르는 캐롤', '2026-12-21')
  returning weekly_playlist_id
)
insert into weekly_playlist_song (weekly_playlist_id, song_info_id, position)
select p.weekly_playlist_id, s.id, s.pos
from p, (values
  (104872, 1), -- All I Want For Christmas Is You – Mariah Carey (TJ 20422)
  (54726, 2), -- 크리스마스니까 – 성시경,박효신,이석훈,서인국,빅스 (TJ 36180)
  (55510, 3), -- 미리 메리 크리스마스 – IU(Feat.천둥(엠블랙)) (TJ 33403)
  (108204, 4), -- Santa Tell Me – Ariana Grande (TJ 22833)
  (105416, 5), -- Last Christmas – Wham (TJ 7520)
  (95130, 6), -- 12월의 기적 (Miracles In December) – EXO (TJ 37753)
  (49198, 7), -- 눈이 오잖아 – 이무진(Feat.헤이즈) (TJ 80831)
  (69161, 8), -- This Christmas – 태연 (TJ 96981)
  (95110, 9), -- 첫 눈 – EXO (TJ 37765)
  (95112, 10), -- 겨울 고백 – 성시경,박효신,서인국,빅스,여동생 (TJ 37768)
  (86135, 11), -- Merry & Happy – 트와이스 (TJ 96982)
  (49085, 12) -- Christmas Tree(그해우리는OST) – V (TJ 80940)
) s(id, pos);
commit;

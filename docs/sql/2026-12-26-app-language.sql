-- 외국어로 쓰는 회원: 기기 토큰의 언어(푸시 문구), 이번 주 플리의 영어 제목과 설명.
-- 운영은 이미지 배포 전에 사용자가 실행한다(이미지가 먼저 뜨면 로그인 때 토큰 저장과 이번 주 플리 조회가 실패한다). 두 번 돌려도 안전하다.
-- 다음 플리부터는 docs/playlists의 insert에 title_en, description_en도 함께 쓴다. 비어 있으면 외국어 앱은 플리 카드를 숨긴다.

set role singsong;

alter table member_device_token add column if not exists lang varchar(5); -- en·vi·th·id, null은 한국어
alter table weekly_playlist add column if not exists title_en varchar(20);
alter table weekly_playlist add column if not exists description_en varchar(255);

update weekly_playlist p set title_en = v.title, description_en = v.description
from (values
    (date '2026-12-21', 'Christmas singalong', 'Carols to sing together in a Santa hat'),
    (date '2026-12-28', 'Last song of 2026', 'Wrap up the year with everyone singing along'),
    (date '2027-01-04', 'New Year warm-up', 'Start the year with songs that lift the room'),
    (date '2027-01-11', 'Winter ballads', 'Songs for a snowy day')
) v(publish_on, title, description)
where p.publish_on = v.publish_on and p.title_en is null;

reset role;

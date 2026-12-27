-- 노래 알림 종류별 선택(신곡·또래 차트·주말). 기존 동의는 셋 다 켜짐으로 남는다.
-- 운영은 이미지 배포 전에 실행한다(이미지가 먼저 뜨면 동의 저장·조회와 재방문 푸시가 실패한다). 두 번 돌려도 안전하다.

set role singsong;

alter table member_marketing_consent
    add column if not exists new_song boolean not null default true,
    add column if not exists peer_chart boolean not null default true,
    add column if not exists weekend boolean not null default true;

reset role;

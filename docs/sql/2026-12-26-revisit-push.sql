-- 재방문 푸시: 광고 수신 동의 표(member_marketing_consent), 알림 종류·보낸 날(notification_history.kind, sent_on)과 하루 한 번 고유 색인,
-- 곡을 넣은 시각(song_info.inserted_at, 기존 곡은 null).
-- 운영은 이미지 배포 전에 사용자가 실행한다(이미지가 먼저 뜨면 동의 저장·회원 탈퇴·알림함 조회가 500). 두 번 돌려도 안전하다.

set role singsong;

create table if not exists member_marketing_consent (
    member_id bigint primary key references member(member_id) on delete cascade,
    agreed boolean not null,
    agreed_at timestamptz,
    updated_at timestamptz not null default now()
);

alter table notification_history add column if not exists kind varchar(20);
alter table notification_history add column if not exists sent_on date;
create unique index if not exists notification_history_push_once
    on notification_history (member_id, kind, sent_on) where kind is not null;

-- 기본값 없이 먼저 추가해야 기존 행이 null로 남고 테이블을 다시 쓰지 않는다
alter table song_info add column if not exists inserted_at timestamptz;
alter table song_info alter column inserted_at set default now();

reset role;

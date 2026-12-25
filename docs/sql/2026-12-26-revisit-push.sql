-- 재방문 푸시: 광고 수신 동의 표(member_marketing_consent) 추가.
-- 운영은 이미지 배포 전에 사용자가 실행한다(이미지가 먼저 뜨면 동의 저장·회원 탈퇴가 500). 두 번 돌려도 안전하다.

set role singsong;

create table if not exists member_marketing_consent (
    member_id bigint primary key references member(member_id) on delete cascade,
    agreed boolean not null,
    agreed_at timestamptz,
    updated_at timestamptz not null default now()
);

reset role;

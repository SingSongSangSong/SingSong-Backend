-- 취향 태그 열 추가 (member_preference.tags).
-- 운영은 이미지 배포 전에 사용자가 실행한다. 두 번 돌려도 안전하다.

set role singsong;
alter table member_preference add column if not exists tags text[];
reset role;

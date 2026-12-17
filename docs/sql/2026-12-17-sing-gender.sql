-- 주로 부르는 노래 성별 열 추가 (member_preference.sing_gender: male|female|any|NULL).
-- 운영은 이미지 배포 전에 사용자가 실행한다(이미지가 먼저 뜨면 취향 API·AI 검색이 500). 두 번 돌려도 안전하다.

set role singsong;
alter table member_preference add column if not exists sing_gender varchar(10);
reset role;

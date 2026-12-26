-- 외국인용 웹 화면에 중국어(간체 zh, 번체 zh-TW)를 넣으며 언어 칸을 넓힌다.
-- 운영은 이미지 배포 전에 사용자가 실행한다(안 넓히면 번체 화면의 하루 개수만 안 쌓인다). 두 번 돌려도 안전하다.

set role singsong;

alter table sing_web_count alter column lang type varchar(5);

reset role;

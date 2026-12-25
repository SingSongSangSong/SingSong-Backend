-- 외국인용 웹 화면(/api/sing)의 하루 개수. 서버 배포 전에 운영 DB에 먼저 넣는다. 여러 번 돌려도 된다. IP·검색어·고른 곡은 담지 않는다.
create table if not exists sing_web_count (
    day date not null, -- 한국 날짜
    lang varchar(2) not null,
    event varchar(8) not null,
    n integer not null,
    primary key (day, lang, event)
);

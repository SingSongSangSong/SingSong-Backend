-- 여행객에게 보일 종류별 대표곡(사람이 고른 순서). 서버 배포 전에 운영 DB에 먼저 넣는다. 여러 번 돌려도 된다.
create table if not exists starter_song (
    kind varchar(4) not null,       -- kpop, jpop, cpop, pop
    position smallint not null,     -- 보이는 순서, 1부터
    song_info_id bigint not null unique,
    primary key (kind, position)
);

-- 한글을 모르는 사람을 위한 곡 이름. 서버와 크롤러 배포 전에 운영 DB에 먼저 넣는다. 여러 번 돌려도 된다.
create table if not exists song_foreign_name (
    song_info_id bigint primary key,
    name_en text not null default '',     -- 확인된 공식 영어 제목만
    name_roman text not null default '',  -- 크롤러가 계산
    artist_en text not null default '',   -- 확인된 공식 영어 표기만
    updated_at timestamptz not null default now()
);
create index if not exists idx_song_foreign_name_en on song_foreign_name using gin (replace(name_en, ' ', '') gin_trgm_ops);
create index if not exists idx_song_foreign_name_roman on song_foreign_name using gin (replace(name_roman, ' ', '') gin_trgm_ops);
create index if not exists idx_song_foreign_artist_en on song_foreign_name using gin (replace(artist_en, ' ', '') gin_trgm_ops);

-- AI 추천용 추가 SQL (pgvector 확장, song_embedding, member_preference, 인덱스).
-- 기존 운영 DB에 돌리는 추가 전용 파일이며, 두 번 돌려도 안전하다.
-- 사전 조건: DB 서버에 pgvector가 설치되어 있어야 한다.

create extension if not exists vector;

create table if not exists song_embedding (
    song_info_id bigint primary key references song_info(song_info_id) on delete cascade,
    embedding vector(768) not null,
    text_hash text not null,
    updated_at timestamptz default now()
);

create table if not exists member_preference (
    member_id bigint primary key references member(member_id) on delete cascade,
    vocal_range varchar(10),
    prefer_easy boolean,
    created_at timestamptz default now(),
    updated_at timestamptz default now()
);
create or replace trigger member_preference_set_updated_at before update on member_preference
    for each row execute function set_updated_at();

create index if not exists song_embedding_hnsw on song_embedding using hnsw (embedding vector_cosine_ops);
create index if not exists idx_member_action_member_created on member_action (member_id, created_at);
create index if not exists idx_member_action_song_created on member_action (song_info_id, created_at);

-- Gemini query top-k (semLimit=100) needs ef_search >= 100; applies to new connections.
alter database singsong set hnsw.ef_search = 100;

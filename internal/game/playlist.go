package game

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"
)

var ErrPlaylistNotFound = errors.New("weekly playlist not found")

const playlistListLimit = 12

type PlaylistSummary struct {
	PlaylistID    int64    `json:"playlistId"`
	Title         string   `json:"title"`
	Description   string   `json:"description"`
	TitleEn       string   `json:"titleEn"` // 외국어 앱이 보인다. 비면 숨긴다
	DescriptionEn string   `json:"descriptionEn"`
	PublishOn     string   `json:"publishOn"`
	SongCount     int      `json:"songCount"`
	Covers        []string `json:"covers"`
}

type PlaylistSong struct {
	SongID     int64  `json:"songId"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album"`
	SongNumber int    `json:"songNumber"`
}

type PlaylistDetail struct {
	PlaylistID    int64          `json:"playlistId"`
	Title         string         `json:"title"`
	Description   string         `json:"description"`
	TitleEn       string         `json:"titleEn"`
	DescriptionEn string         `json:"descriptionEn"`
	PublishOn     string         `json:"publishOn"`
	Songs         []PlaylistSong `json:"songs"`
}

// WeeklyPlaylists: today(KST YYYY-MM-DD)까지 공개된 플리, 최신순 최대 12개. 표지는 앞쪽 곡의 http 앨범 최대 4개.
func WeeklyPlaylists(ctx context.Context, db *sql.DB, today string) ([]PlaylistSummary, error) {
	rows, err := db.QueryContext(ctx, `select p.weekly_playlist_id, p.title, coalesce(p.description,''), coalesce(p.title_en,''), coalesce(p.description_en,''), to_char(p.publish_on,'YYYY-MM-DD'),
			(select count(*) from weekly_playlist_song ps join song_info s using (song_info_id)
				where ps.weekly_playlist_id = p.weekly_playlist_id and s.deleted_at is null),
			array(select album from (
				select s.album, ps.position from weekly_playlist_song ps join song_info s using (song_info_id)
				where ps.weekly_playlist_id = p.weekly_playlist_id and s.deleted_at is null and s.album like 'http%'
				order by ps.position limit 4) c order by position)
		from weekly_playlist p where p.publish_on <= $1::date
		order by p.publish_on desc limit $2`, today, playlistListLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlaylistSummary{}
	m := pgtype.NewMap()
	for rows.Next() {
		p := PlaylistSummary{Covers: []string{}}
		if err := rows.Scan(&p.PlaylistID, &p.Title, &p.Description, &p.TitleEn, &p.DescriptionEn, &p.PublishOn, &p.SongCount, m.SQLScanner(&p.Covers)); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// WeeklyPlaylist: 공개된 플리 하나와 곡(순서대로, 지워진 곡 제외). 없거나 아직 미공개면 ErrPlaylistNotFound.
func WeeklyPlaylist(ctx context.Context, db *sql.DB, id int64, today string) (PlaylistDetail, error) {
	var p PlaylistDetail
	err := db.QueryRowContext(ctx, `select weekly_playlist_id, title, coalesce(description,''), coalesce(title_en,''), coalesce(description_en,''), to_char(publish_on,'YYYY-MM-DD')
		from weekly_playlist where weekly_playlist_id = $1 and publish_on <= $2::date`, id, today).
		Scan(&p.PlaylistID, &p.Title, &p.Description, &p.TitleEn, &p.DescriptionEn, &p.PublishOn)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrPlaylistNotFound
	}
	if err != nil {
		return p, err
	}
	rows, err := db.QueryContext(ctx, `select s.song_info_id, s.song_name, s.artist_name, coalesce(s.album,''), s.song_number
		from weekly_playlist_song ps join song_info s using (song_info_id)
		where ps.weekly_playlist_id = $1 and s.deleted_at is null order by ps.position`, id)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	p.Songs = []PlaylistSong{}
	for rows.Next() {
		var s PlaylistSong
		if err := rows.Scan(&s.SongID, &s.Title, &s.Artist, &s.Album, &s.SongNumber); err != nil {
			return p, err
		}
		p.Songs = append(p.Songs, s)
	}
	return p, rows.Err()
}

package handler

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/volatiletech/null/v8"
)

// englishTagToColumn: v1 태그(영어)를 Pinecone 없이 song_info 태그 컬럼으로 대체할 때 쓴다. v1 태그와 v4 태그는 1:1이 아니라 의미가 가까운 컬럼으로 근사했다.
var englishTagToColumn = map[string]string{
	"Dance Actively": "dance",
	"I want to Rest": "ballads",
	"when i Break up with someone who i care a lot": "breakup",
	"Between Exciting and Calm mood":                "rnb",
	"rainday i am sad":                              "rainy",
	"Christmas for both children and adult":         "carol",
	"Bass songs that are easy":                      "low",
	"really hard Soprano":                           "high",
	"early stage of crush":                          "ssum",
	"reminiscence of the past":                      "classics",
	"Duet":                                          "duet",
	"celebrate the wedding":                         "wedding",
	"army":                                          "military",
	"ending songs":                                  "finale",
	"for old people or senior":                      "office",
	"PopStar":                                       "pop",
}

// songFilter narrows a tag's list; the zero value keeps every song in recommend order.
type songFilter struct {
	Popular bool   // Melon likes order
	NoMR    bool   `json:"noMr"`
	Gender  string `json:"gender"` // male|female|mixed, other values ignored
	Decade  int    `json:"decade"` // 1990 = 1990–1999, 0 = any
}

// querySongsByTag returns songs flagged by column (a whitelisted song_info boolean column, see MapTagToColumnV4),
// ordered by tj_score + keep_count + comment_count, or with f.Popular by Melon likes (none last).
func querySongsByTag(ctx context.Context, db *sql.DB, memberId int64, column string, limit, offset int, f songFilter) ([]refreshResponse, error) {
	order := "(COALESCE(result.tj_score,0) + result.keep_count + result.comment_count) DESC"
	if f.Popular {
		order = "COALESCE(result.melon_likes,0) DESC"
	}
	gender := map[string]string{"male": "남성", "female": "여성", "mixed": "혼성"}[f.Gender]
	//todo: tj_score, 댓글, keep, 멜론 좋아요 종합적으로 반영
	query := fmt.Sprintf(`
		SELECT * FROM (
			SELECT 
				si.song_info_id, si.song_number, si.song_name, si.artist_name, 
				si.album, si.is_mr, si.is_live, si.melon_song_id, si.lyrics_video_link, si.tj_youtube_link, si.tj_score, si.melon_likes,
				COUNT(DISTINCT c.comment_id) AS comment_count,
				COUNT(DISTINCT ks.keep_song_id) AS keep_count,
				EXISTS (
					SELECT 1 FROM keep_song WHERE song_info_id = si.song_info_id AND deleted_at IS NULL AND keep_list_id IN (
						SELECT keep_list_id FROM keep_list WHERE member_id = $1 AND deleted_at IS NULL
					)
				) AS is_keep
			FROM song_info si
			LEFT JOIN comment c ON si.song_info_id = c.song_info_id AND c.deleted_at IS NULL
			LEFT JOIN keep_song ks ON si.song_info_id = ks.song_info_id AND ks.deleted_at IS NULL
			WHERE si.%s = TRUE
				AND (NOT $4 OR si.is_mr IS NOT TRUE)
				AND ($5 = '' OR si.artist_gender = $5)
				AND ($6 = 0 OR si.year BETWEEN $6 AND $6 + 9)
			GROUP BY si.song_info_id
		) AS result
		ORDER BY %s, result.song_info_id DESC
		LIMIT $2 OFFSET $3
	`, column, order)

	rows, err := db.QueryContext(ctx, query, memberId, limit, offset, f.NoMR, gender, f.Decade)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	songs := make([]refreshResponse, 0, limit)
	for rows.Next() {
		var songInfoId int64
		var songNumber, commentCount, keepCount int
		var songName, artistName string
		var album, melonSongId, lyricsLink, tjLink null.String
		var isMr, isLive null.Bool
		var isKeep bool
		var tjScore null.Float32
		var melonLikes null.Int

		if err := rows.Scan(
			&songInfoId, &songNumber, &songName, &artistName,
			&album, &isMr, &isLive, &melonSongId,
			&lyricsLink, &tjLink, &tjScore, &melonLikes,
			&commentCount, &keepCount, &isKeep,
		); err != nil {
			return nil, err
		}

		songs = append(songs, refreshResponse{
			SongNumber:        songNumber,
			SongName:          songName,
			SingerName:        artistName,
			Album:             album.String,
			IsKeep:            isKeep,
			SongInfoId:        songInfoId,
			IsMr:              isMr.Bool,
			IsLive:            isLive.Bool,
			KeepCount:         keepCount,
			CommentCount:      commentCount,
			MelonLink:         CreateMelonLinkByMelonSongId(melonSongId),
			LyricsYoutubeLink: lyricsLink.String,
			TJYoutubeLink:     tjLink.String,
			LyricsVideoID:     ExtractVideoID(lyricsLink.String),
			TJVideoID:         TJVideoID(tjLink.String),
		})
	}
	return songs, rows.Err()
}

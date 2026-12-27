package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// 로그인 없는 웹 화면(코노 방)이 함께 쓰는 것: 이름 정리, 오류, 곡 찾기.
// message는 화면에 그대로 보이는 글이고, 내부 오류 글은 내보내지 않는다.

const (
	webNameMax   = 8
	webBodyMax   = 4 << 10
	webSongsMax  = 20
	webRetryText = "잠시 후 다시 시도해 주세요"
)

// blankLetters look like nothing but are not spaces: Hangul fillers and the braille blank ("투명 닉네임").
const blankLetters = "\u3164\u115f\u1160\uffa0\u2800"

// cleanName drops control and invisible characters (keeping the emoji joiner), trims, and reports whether at most 8 characters are left.
func cleanName(s string) (string, bool) {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || (unicode.Is(unicode.Cf, r) && r != '\u200d') || strings.ContainsRune(blankLetters, r) {
			return -1
		}
		return r
	}, s))
	if strings.Trim(s, "\u200d") == "" {
		return "", true
	}
	if utf8.RuneCountInString(s) > webNameMax {
		return "", false
	}
	return s, true
}

// webReport skips cancelled requests: a friend closing the page mid-search is not an error.
func webReport(c *gin.Context, err error) {
	if c.Request.Context().Err() == nil {
		pkg.SendToSentryWithStack(c, err)
	}
}

func webFail(c *gin.Context, err error) {
	webReport(c, err)
	pkg.BaseResponse(c, http.StatusInternalServerError, webRetryText, nil)
}

// webBody reads a small JSON body, or writes a 400 and returns false.
func webBody(c *gin.Context, dst any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, webBodyMax)
	if err := c.ShouldBindJSON(dst); err != nil {
		pkg.BaseResponse(c, http.StatusBadRequest, "잘못된 요청이에요", nil)
		return false
	}
	return true
}

type webSong struct {
	SongID     int64  `json:"songId"`
	SongNumber int    `json:"songNumber"`
	SongName   string `json:"songName"`
	SingerName string `json:"singerName"`
}

// uniqueWebSongs keeps the first of each same song (MR·live rows look identical on the page), up to webSongsMax.
func uniqueWebSongs(songs []webSong) []webSong {
	seen, out := map[string]bool{}, []webSong{}
	for _, s := range songs {
		k := airec.DedupeKey(s.SongName, s.SingerName)
		if seen[k] {
			continue
		}
		seen[k] = true
		if out = append(out, s); len(out) == webSongsMax {
			break
		}
	}
	return out
}

func findWebSongs(ctx context.Context, db *sql.DB, q string) ([]webSong, error) {
	songs, err := webSongRows(ctx, db, q, webSongsMax)
	return uniqueWebSongs(songs), err
}

// webSongRows finds up to limit songs by title and limit by artist, the best titles first.
// When q has no Hangul and is an artist's name, only the titles that are the same stay before the artist's songs: "PSY" is not Psycho.
func webSongRows(ctx context.Context, db *sql.DB, q string, limit int) ([]webSong, error) {
	byName, err := searchSongsByName(ctx, db, q, limit, 0)
	if err != nil {
		return nil, err
	}
	byArtist, err := searchSongsByArtist(ctx, db, q, limit, 0)
	if err != nil {
		return nil, err
	}
	half := min(len(byName), webSongsMax/2)
	if half > 0 && len(byArtist) > 0 && !hangul.MatchString(q) {
		artist := byArtist[0] // 똑같이 맞은 곡이 맨 앞에 온다
		ids := []int64{artist.SongInfoID}
		for _, s := range byName[:half] {
			ids = append(ids, s.SongInfoID)
		}
		names, err := foreignNames(ctx, db, ids)
		if err != nil {
			return nil, err
		}
		singers := append(strings.Split(artistNote.ReplaceAllString(artist.ArtistName, "$1"), ","), names[artist.SongInfoID].singer)
		if sameName(q, singers...) || sameName(airec.ArtistAlias(q), singers...) {
			other := slices.IndexFunc(byName[:half], func(s *models.SongInfo) bool {
				return !sameName(q, s.SongName, names[s.SongInfoID].NameEn, names[s.SongInfoID].NameRoman)
			})
			if other >= 0 {
				half = other
			}
		}
	}
	songs := []webSong{}
	for _, list := range []models.SongInfoSlice{byName[:half], byArtist, byName[half:]} {
		for _, s := range list {
			if !s.DeletedAt.Valid {
				songs = append(songs, webSong{s.SongInfoID, s.SongNumber, s.SongName, s.ArtistName})
			}
		}
	}
	return songs, nil
}

// sameName reports whether q is one of the names, ignoring case, spaces and punctuation.
func sameName(q string, names ...string) bool {
	bare := func(s string) string { return asciiPunct.ReplaceAllString(strings.ToLower(noSpaces(s)), "") }
	return bare(q) != "" && slices.ContainsFunc(names, func(name string) bool { return bare(name) == bare(q) })
}

// popularWebSongs is this hour's chart, or the most-liked songs when the chart is missing or Redis is down.
func popularWebSongs(ctx context.Context, db *sql.DB, rdb *redis.Client, now time.Time) ([]webSong, error) {
	base, err := chartKeyBase(now)
	if err != nil {
		return nil, err
	}
	songs := []webSong{}
	raw := soon(func() []byte {
		b, err := rdb.Get(ctx, base+"_MIXED_ALL").Bytes()
		if err != nil && !errors.Is(err, redis.Nil) {
			log.Printf("web chart: %v", err)
		}
		return b
	})
	if len(raw) > 0 {
		var chart []V2RedisChartResponse
		if err := json.Unmarshal(raw, &chart); err != nil {
			log.Printf("web chart: %v", err)
		} else {
			for _, s := range chart {
				songs = append(songs, webSong{int64(s.SongInfoId), s.SongNumber, s.SongName, s.ArtistName})
			}
		}
	}
	if len(songs) > 0 {
		return uniqueWebSongs(songs), nil
	}
	rows, err := db.QueryContext(ctx, `select song_info_id, song_number, song_name, artist_name from song_info where deleted_at is null
		order by melon_likes desc nulls last, song_info_id limit $1`, webSongsMax*2)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s webSong
		if err := rows.Scan(&s.SongID, &s.SongNumber, &s.SongName, &s.SingerName); err != nil {
			return nil, err
		}
		songs = append(songs, s)
	}
	return uniqueWebSongs(songs), rows.Err()
}

// storeURL picks the visitor's app store from the User-Agent.
func storeURL(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		return "https://apps.apple.com/app/id6847138552"
	case strings.Contains(ua, "Android"):
		return "https://play.google.com/store/apps/details?id=com.singsongsangsong_frontend"
	}
	return "https://linktr.ee/singsong7"
}

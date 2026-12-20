package airec

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
)

const defaultEmbedPause = time.Minute // 100 songs per request would exceed Gemini's per-minute token limit any faster

// embedPause is the wait between Gemini requests (tests set it to 0).
var embedPause = defaultEmbedPause

// ConfigureEmbedPause sets embedPause from a Go duration string (the EMBED_PAUSE env); empty or invalid means 60s.
func ConfigureEmbedPause(s string) time.Duration {
	embedPause = defaultEmbedPause
	if n, err := strconv.Atoi(s); err == nil { // bare number = seconds
		s = strconv.Itoa(n) + "s"
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		embedPause = d
	}
	return embedPause
}

type SongRow struct {
	ID                                                         int64
	Title, Artist, Genre, Country, Gender, ArtistType, Summary string
	Year                                                       int
	Tags                                                       []string
}

// SongText is the text we embed. It never includes raw lyrics.
func SongText(r SongRow) string {
	lines := []string{"제목: " + r.Title, "가수: " + r.Artist}
	add := func(label, v string) {
		if v != "" {
			lines = append(lines, label+": "+v)
		}
	}
	add("장르", r.Genre)
	if r.Year > 0 {
		lines = append(lines, fmt.Sprintf("발매: %d년", r.Year))
	}
	add("나라", r.Country)
	add("가수 성별", r.Gender)
	add("가수 유형", r.ArtistType)
	labels := make([]string, len(r.Tags))
	for i, t := range r.Tags {
		labels[i] = TagLabel[t]
	}
	add("상황", strings.Join(labels, ", "))
	add("가사 요약", r.Summary)
	return strings.Join(lines, "\n")
}

type embedJob struct {
	id         int64
	text, hash string
}

// pendingSongs lists live songs whose vector is missing or built from different text, known songs (KnownMinLikes) then most popular first
// (the free tier embeds ~1,000 songs a day, so the songs people actually look for go first).
func pendingSongs(ctx context.Context, db *sql.DB) ([]embedJob, error) {
	rows, err := db.QueryContext(ctx, `select s.song_info_id, s.song_name, s.artist_name, coalesce(s.genre,''), coalesce(s.country,''),
		coalesce(s.artist_gender,''), coalesce(s.artist_type,''), coalesce(s.lyrics_summary,''), coalesce(s.year,0), `+tagSelect()+`, coalesce(e.text_hash,'')
		from song_info s left join song_embedding e on e.song_info_id = s.song_info_id
		where s.deleted_at is null
		order by coalesce(s.melon_likes,0) >= `+strconv.Itoa(KnownMinLikes)+` desc, coalesce(s.tj_score,0) + s.popularity desc, coalesce(s.melon_likes,0) desc, s.song_info_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []embedJob
	for rows.Next() {
		var r SongRow
		var tags, old string
		if err := rows.Scan(&r.ID, &r.Title, &r.Artist, &r.Genre, &r.Country, &r.Gender, &r.ArtistType, &r.Summary, &r.Year, &tags, &old); err != nil {
			return nil, err
		}
		if tags != "" {
			r.Tags = strings.Split(tags, ",")
		}
		text := SongText(r)
		sum := sha1.Sum([]byte(text))
		if h := hex.EncodeToString(sum[:]); h != old {
			jobs = append(jobs, embedJob{r.ID, text, h})
		}
	}
	return jobs, rows.Err()
}

// RunEmbed embeds changed songs 100 per request until done, budget requests are used, or Gemini rate-limits (not an error).
// A failed request is retried once (it uses budget); a second failure in a row is returned.
func RunEmbed(ctx context.Context, db *sql.DB, g *Gemini, budget int) (embedded int, err error) {
	if g == nil {
		return 0, nil
	}
	jobs, err := pendingSongs(ctx, db)
	if err != nil {
		return 0, err
	}
	retried := false
	for calls := 0; len(jobs) > 0 && calls < budget; calls++ {
		if calls > 0 {
			select {
			case <-time.After(embedPause):
			case <-ctx.Done():
				return embedded, ctx.Err()
			}
		}
		chunk := jobs[:min(embedBatch, len(jobs))]
		texts := make([]string, len(chunk))
		for i, j := range chunk {
			texts[i] = j.text
		}
		vecs, err := g.Embed(ctx, texts, "RETRIEVAL_DOCUMENT")
		if errors.Is(err, ErrRateLimited) {
			log.Printf("embed stopped: gemini rate limited (429) after %d songs, %d songs left", embedded, len(jobs))
			return embedded, nil
		}
		if err != nil && !retried && ctx.Err() == nil { // Gemini's odd 500 or slow reply: send the same chunk once more after the pause
			retried = true
			log.Printf("embed retry after %d songs: %v", embedded, err)
			continue
		}
		if err != nil {
			return embedded, err
		}
		if err := saveVectors(ctx, db, chunk, vecs); err != nil {
			return embedded, err
		}
		jobs = jobs[len(chunk):]
		embedded += len(chunk)
		retried = false
	}
	if len(jobs) > 0 {
		log.Printf("embed budget used: %d songs left", len(jobs))
	}
	return embedded, nil
}

func saveVectors(ctx context.Context, db *sql.DB, chunk []embedJob, vecs [][]float32) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, j := range chunk {
		if _, err := tx.ExecContext(ctx, `insert into song_embedding (song_info_id, embedding, text_hash, updated_at) values ($1, $2::vector, $3, now())
			on conflict (song_info_id) do update set embedding = excluded.embedding, text_hash = excluded.text_hash, updated_at = now()`,
			j.id, VectorLiteral(vecs[i]), j.hash); err != nil {
			return err
		}
	}
	return tx.Commit()
}

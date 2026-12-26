package airec

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type SongRef struct{ Title, Artist string }

type Query struct {
	Songs                      []SongRef
	Artists, Genres, Tags      []string
	ExcludeArtists             []string // "X 말고": every X song is dropped
	LikeArtists                []string // "X 같은/X 분위기": X's songs seed similar songs, X is not wanted itself
	Gender                     string   // male|female|mixed|""
	YearFrom, YearTo           int
	Country, Difficulty, Vocal string // difficulty easy|hard, vocal high|low
	Popular, WantMR, WantLive  bool
	// SingGender (male|female) is a filter only, never parsed, scored or relaxed: keeps that gender and 혼성, drops unknown.
	SingGender string `json:"-"`
}

func (q Query) HasConditions() bool {
	return len(q.Songs)+len(q.Artists)+len(q.ExcludeArtists)+len(q.LikeArtists)+len(q.Genres)+len(q.Tags) > 0 || q.Gender != "" ||
		q.YearFrom != 0 || q.YearTo != 0 || q.Country != "" || q.Difficulty != "" || q.Vocal != "" ||
		q.Popular || q.WantMR || q.WantLive
}

type Vocab struct{ Genres, Countries []string }

var Tags = []string{"classics", "finale", "high", "low", "rnb", "breakup", "ballads", "dance", "duet", "ssum", "carol", "rainy", "pop", "office", "wedding", "military", "hiphop", "jpop", "musical", "band"}

var TagLabel = map[string]string{
	"breakup": "이별", "ballads": "발라드", "ssum": "썸", "carol": "캐롤", "duet": "듀엣", "rainy": "비 오는 날",
	"wedding": "축가", "military": "군대", "office": "회식", "finale": "마무리", "classics": "명곡", "dance": "신나는",
	"high": "고음", "low": "저음", "rnb": "알앤비", "pop": "팝", "hiphop": "힙합", "jpop": "J-POP", "musical": "뮤지컬", "band": "밴드",
}

func LoadVocab(ctx context.Context, db *sql.DB) (Vocab, error) {
	col := func(c string) ([]string, error) {
		rows, err := db.QueryContext(ctx, "select distinct "+c+" from song_info where "+c+" is not null and "+c+" <> '' and deleted_at is null")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				return nil, err
			}
			out = append(out, s)
		}
		return out, rows.Err()
	}
	var v Vocab
	var err error
	// Melon stores compound genres ("발라드, 국내드라마"); the vocab holds the single parts.
	rows, err := db.QueryContext(ctx, `select distinct trim(g) from song_info, unnest(string_to_array(genre, ',')) g
		where deleted_at is null and trim(g) <> ''`)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return v, err
		}
		v.Genres = append(v.Genres, s)
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	v.Countries, err = col("country")
	return v, err
}

func Normalize(text string) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	if len(r) > 255 {
		r = r[:255]
	}
	return string(r)
}

func str() map[string]any { return map[string]any{"type": "STRING"} }
func strs() map[string]any {
	return map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}}
}

var querySchema = map[string]any{"type": "OBJECT", "properties": map[string]any{
	"songs": map[string]any{"type": "ARRAY", "items": map[string]any{"type": "OBJECT", "properties": map[string]any{
		"title": str(), "artist": str()}}},
	"artists": strs(), "exclude_artists": strs(), "like_artists": strs(), "genres": strs(), "tags": strs(),
	"gender": str(), "year_from": map[string]any{"type": "INTEGER"}, "year_to": map[string]any{"type": "INTEGER"},
	"country": str(), "difficulty": str(), "vocal": str(),
	"popular": map[string]any{"type": "BOOLEAN"}, "want_mr": map[string]any{"type": "BOOLEAN"}, "want_live": map[string]any{"type": "BOOLEAN"},
}}

func ParseWithGemini(ctx context.Context, g *Gemini, v Vocab, text string, foreign bool) (Query, error) {
	sys := "You turn a Korean karaoke song request into search conditions. Leave anything not stated empty. " +
		"genres must come from: " + strings.Join(v.Genres, ", ") + ". countries must come from: " + strings.Join(v.Countries, ", ") +
		". tags must come from: " + strings.Join(Tags, ", ") +
		". gender is male, female or mixed (singer gender). difficulty is easy or hard. vocal is high or low. " +
		"songs are specific titles with artist. artists are singers whose own songs are wanted. " +
		"exclude_artists are singers to leave out (X 말고, X 빼고, X 제외, X 아닌). " +
		"like_artists are singers used only as a reference for the vibe (X 같은, X 스타일, X 느낌, X 분위기, X랑 비슷한); do not also put them in artists. " +
		"A singer can be in both like_artists and exclude_artists (X 좋아하는데 X 말고 비슷한)."
	if foreign {
		sys += " This request may be in English, Vietnamese, Thai, Indonesian, Chinese, Japanese or another language; read it the same way. " +
			"Keep song titles and singer names as written, or in their official Korean spelling."
	}
	raw, err := g.GenerateJSON(ctx, sys, text, querySchema)
	if err != nil {
		return Query{}, err
	}
	return decodeQuery(raw, v)
}

// decodeQuery reads Gemini's reply and drops every value outside the allowed lists.
func decodeQuery(raw []byte, v Vocab) (Query, error) {
	var r struct {
		Songs                              []struct{ Title, Artist string }
		Artists, Genres, Tags              []string
		ExcludeArtists                     []string `json:"exclude_artists"`
		LikeArtists                        []string `json:"like_artists"`
		Gender, Country, Difficulty, Vocal string
		YearFrom                           int `json:"year_from"`
		YearTo                             int `json:"year_to"`
		Popular                            bool
		WantMR                             bool `json:"want_mr"`
		WantLive                           bool `json:"want_live"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return Query{}, err
	}
	q := Query{Artists: r.Artists, ExcludeArtists: r.ExcludeArtists, LikeArtists: r.LikeArtists, Popular: r.Popular, WantMR: r.WantMR, WantLive: r.WantLive, YearFrom: r.YearFrom, YearTo: r.YearTo}
	for _, s := range r.Songs {
		if s.Title != "" || s.Artist != "" {
			q.Songs = append(q.Songs, SongRef{s.Title, s.Artist})
		}
	}
	q.Genres, q.Tags = allowed(r.Genres, v.Genres), allowed(r.Tags, Tags)
	q.Country = one(r.Country, v.Countries...)
	q.Gender = one(r.Gender, "male", "female", "mixed")
	q.Difficulty = one(r.Difficulty, "easy", "hard")
	q.Vocal = one(r.Vocal, "high", "low")
	if q.YearFrom > q.YearTo && q.YearTo != 0 || q.YearFrom < 0 || q.YearTo < 0 {
		q.YearFrom, q.YearTo = 0, 0
	}
	return q, nil
}

func allowed(vals, list []string) (out []string) {
	for _, x := range vals {
		if slices.Contains(list, x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return
}

func one(x string, list ...string) string {
	if slices.Contains(list, x) {
		return x
	}
	return ""
}

// flash-lite took over 2s on 16 of 46 prod eval queries (2026-12-07); a wrong fallback costs more than 2s more wait.
const parseTimeout = 4 * time.Second

// ParseCached returns path "cache", "gemini" or "fallback". Gemini failure is never an error.
// foreign: the question is not Korean, so the Korean word rules do not apply.
func ParseCached(ctx context.Context, rdb *redis.Client, g *Gemini, db *sql.DB, v Vocab, text string, foreign bool) (q Query, path string) {
	text = Normalize(text)
	sum := sha1.Sum([]byte(text))
	key := "airec:q4:" + hex.EncodeToString(sum[:]) // q4: q3 entries were cached before checkAgainstText
	if foreign {                                    // read by other rules
		key += ":f"
	}
	if rdb != nil {
		if b, err := rdb.Get(ctx, key).Bytes(); err == nil && json.Unmarshal(b, &q) == nil {
			return q, "cache"
		}
	}
	if g != nil {
		gctx, cancel := context.WithTimeout(ctx, parseTimeout)
		gq, err := ParseWithGemini(gctx, g, v, text, foreign)
		cancel()
		if err == nil {
			addNegatedArtists(&gq, text)
			if !foreign {
				checkAgainstText(&gq, text)
			}
			resolveQueryArtists(ctx, db, &gq)
			if b, err := json.Marshal(gq); err == nil && rdb != nil {
				rdb.Set(ctx, key, b, 24*time.Hour) // cache errors are ignored
			}
			return gq, "gemini"
		}
		log.Printf("airec gemini fallback: %v", err) // errors carry status/URL only, never the sentence or key
	}
	return ParseFallback(ctx, db, v, text), "fallback"
}

// addNegatedArtists backs Gemini up with the fallback's rule: a singer it named that the sentence follows with 말고/아닌/빼고/제외
// is excluded too (flash-lite sometimes leaves "빅뱅은 아닌" in like_artists only). Names absent from the sentence are skipped.
func addNegatedArtists(q *Query, text string) {
	low := strings.ToLower(text)
	for _, a := range slices.Concat(q.Artists, q.LikeArtists) {
		la := strings.ToLower(a)
		if la != "" && strings.Contains(low, la) && !slices.Contains(q.ExcludeArtists, a) && negatedArtist(low, la) {
			q.ExcludeArtists = append(q.ExcludeArtists, a)
		}
	}
}

var hangul = regexp.MustCompile(`[가-힣ㄱ-ㅎㅏ-ㅣ]`)

var (
	eraWords   = []string{"년대", "요즘", "최신", "최근", "옛날", "예전", "추억", "올해", "작년"}
	vocalWords = []string{"고음", "저음", "지르", "높은", "낮은", "샤우팅", "터지", "음역", "하이톤", "베이스"}
	genderOf   = map[string]string{"남자": "male", "남성": "male", "여자": "female", "여성": "female", "혼성": "mixed"}
)

var keyWord = regexp.MustCompile(`(여자|남자|여성|남성|여|남)\s?키`)

// checkAgainstText keeps Gemini to what the sentence says (flash-lite made up years, vocal range and a song on 3 of 8
// cached prod queries, and missed "여자" in "여자발리드"): it fills a gender the sentence names and drops years, vocal
// range and songs the sentence gives no word for.
func checkAgainstText(q *Query, text string) {
	has := func(words []string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(text, w) })
	}
	if keyWord.MatchString(text) { // "여자키로" is about the key, not the singer: only the rest of the sentence names one
		text, q.Gender = keyWord.ReplaceAllString(text, " "), ""
	}
	if q.Gender == "" {
		found := map[string]bool{}
		for _, tok := range strings.Fields(text) {
			for w, g := range genderOf {
				if rest, ok := strings.CutPrefix(tok, w); ok && !strings.HasPrefix(rest, "친구") { // 여자친구 is a group or a girlfriend
					found[g] = true
				}
			}
		}
		if len(found) == 1 {
			for g := range found {
				q.Gender = g
			}
		}
	}
	if (q.YearFrom != 0 || q.YearTo != 0) && !strings.ContainsAny(text, "0123456789") && !has(eraWords) {
		q.YearFrom, q.YearTo = 0, 0
	}
	if q.Vocal != "" && !has(vocalWords) {
		q.Vocal = ""
	}
	squashed := squash(text)
	q.Songs = slices.DeleteFunc(q.Songs, func(s SongRef) bool {
		in := func(x string) bool { x = squash(x); return x != "" && strings.Contains(squashed, x) }
		return !in(s.Title) && !in(s.Artist)
	})
	if len(q.Songs) == 0 {
		q.Songs = nil
	}
}

// squash lowercases and drops spaces, symbols and bracketed parts, like DedupeKey.
func squash(s string) string { return strings.TrimSuffix(DedupeKey(s, ""), "|") }

// resolveQueryArtists maps every artist list to DB names. Exclusions also keep Gemini's spelling, so a song filed
// under the other spelling still drops; artists that are only a reference or excluded are not wanted themselves.
func resolveQueryArtists(ctx context.Context, db *sql.DB, q *Query) {
	q.Artists = resolveArtists(ctx, db, q.Artists)
	q.LikeArtists = resolveArtists(ctx, db, q.LikeArtists)
	for _, n := range resolveArtists(ctx, db, q.ExcludeArtists) {
		if !slices.Contains(q.ExcludeArtists, n) {
			q.ExcludeArtists = append(q.ExcludeArtists, n)
		}
	}
	q.Artists = slices.DeleteFunc(q.Artists, func(a string) bool {
		return slices.Contains(q.LikeArtists, a) || slices.Contains(q.ExcludeArtists, a)
	})
}

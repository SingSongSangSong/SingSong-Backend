package handler

import (
	"cmp"
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"SingSong-Server/internal/airec"
)

// 외국인용 웹 화면(/api/sing)이 보이는 곡과 가수. 화면과 주소는 singWeb.go.

const (
	singPopularMax = 20
	singArtistMax  = 300
	singArtistsTTL = time.Hour
)

// singSong is one line on the page. Sub is the title the machine shows, empty when Title already is it.
type singSong struct {
	ID         int64  `json:"id"`
	Number     int    `json:"number"`
	Title      string `json:"title"`
	Sub        string `json:"sub"`
	Artist     string `json:"artist"`
	ArtistSlug string `json:"slug"`
}

type singArtist struct {
	Slug, Name string
	Keys       []string // 우리 표에 적힌 이름들(소문자, 빈칸 없음)
	Songs      int
	KPop       bool
	likes      int64
}

type singArtists struct {
	list          []*singArtist // 좋아요 합 순
	bySlug, byKey map[string]*singArtist
}

var asciiWord = regexp.MustCompile(`[a-z0-9]`)

// singSlug is the artist's name in a URL: lower-case letters and digits. Empty when the name has Hangul or nothing to type.
func singSlug(name string) string {
	slug := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
	if hangul.MatchString(slug) || !asciiWord.MatchString(slug) {
		return ""
	}
	return slug
}

func singTitle(name, en, roman string) (title, sub string) {
	switch short, _, _ := strings.Cut(roman, "("); { // 괄호 안은 제목에 이미 있다
	case en != "" && strings.TrimSpace(short) != "":
		return en, name + " (" + strings.TrimSpace(short) + ")"
	case en != "":
		return en, name
	case roman != "":
		return roman, name
	}
	return name, ""
}

// singArtistSQL is the artist's name without the note at the end: "방탄소년단(Feat.Lauv)" is 방탄소년단, "(여자)아이들" stays.
const singArtistSQL = `regexp_replace(s.artist_name, '(.)\(.*$', '\1')`

// loadSingArtists groups songs by singArtistSQL.
// 영어 이름이 같으면 한 가수로 합친다: 우리 표에는 "BTS"와 "방탄소년단"이 섞여 있다.
func loadSingArtists(ctx context.Context, db *sql.DB) (*singArtists, error) {
	rows, err := db.QueryContext(ctx, `select lower(replace(`+singArtistSQL+`, ' ', '')) as key,
			coalesce(mode() within group (order by nullif(f.artist_en, '')), mode() within group (order by trim(`+singArtistSQL+`))),
			count(*), sum(coalesce(s.melon_likes, 0))::bigint, count(*) filter (where coalesce(s.country, 'KOR') = 'KOR')
		from song_info s left join song_foreign_name f using (song_info_id)
		where s.deleted_at is null and not coalesce(s.is_mr, false) and not coalesce(s.is_live, false) and `+singArtistSQL+` not like '%,%'
		group by 1 order by 4 desc, 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &singArtists{bySlug: map[string]*singArtist{}, byKey: map[string]*singArtist{}}
	for rows.Next() {
		var key string
		var korean int
		a := singArtist{}
		if err := rows.Scan(&key, &a.Name, &a.Songs, &a.likes, &korean); err != nil {
			return nil, err
		}
		a.Slug, a.KPop = singSlug(a.Name), korean*2 > a.Songs
		if a.Slug == "" {
			continue
		}
		have := out.bySlug[a.Slug]
		if have == nil {
			have = &a
			out.bySlug[a.Slug] = have
			out.list = append(out.list, have)
		} else {
			have.Songs, have.likes = have.Songs+a.Songs, have.likes+a.likes
		}
		have.Keys = append(have.Keys, key)
		out.byKey[key] = have
	}
	slices.SortStableFunc(out.list, func(a, b *singArtist) int { return cmp.Compare(b.likes, a.likes) })
	return out, rows.Err()
}

// cachedSingArtists reloads once an hour; while a reload fails, the old list keeps working.
func cachedSingArtists(db *sql.DB, now func() time.Time) func(context.Context) (*singArtists, error) {
	var mu sync.Mutex
	var have *singArtists
	var at time.Time
	return func(ctx context.Context) (*singArtists, error) {
		mu.Lock()
		defer mu.Unlock()
		if have != nil && now().Sub(at) < singArtistsTTL {
			return have, nil
		}
		fresh, err := loadSingArtists(ctx, db)
		if err != nil {
			if have != nil {
				return have, nil
			}
			return nil, err
		}
		have, at = fresh, now()
		return have, nil
	}
}

var artistNote = regexp.MustCompile(`(.)\(.*$`) // singArtistSQL과 같게

// find returns the artist of a song, or nil. For a song by several it is the first one who has a page, and alone is false.
func (a *singArtists) find(artistName string) (found *singArtist, alone bool) {
	keys := strings.Split(artistNote.ReplaceAllString(strings.ToLower(noSpaces(artistName)), "$1"), ",")
	for _, key := range keys {
		if found := a.byKey[key]; found != nil {
			return found, len(keys) == 1
		}
	}
	return nil, false
}

// singQuery reads songs in the order of rest. The same title by the same artist (remixes, other numbers) is listed once.
func singQuery(ctx context.Context, db *sql.DB, artists *singArtists, limit int, rest string, args ...any) ([]singSong, error) {
	rows, err := db.QueryContext(ctx, `select s.song_info_id, s.song_number, s.song_name, s.artist_name,
			coalesce(f.name_en, ''), coalesce(f.name_roman, ''), coalesce(f.artist_en, '')
		from song_info s left join song_foreign_name f using (song_info_id) where s.deleted_at is null and `+rest, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen, songs := map[string]bool{}, []singSong{}
	for rows.Next() && len(songs) < limit {
		var s singSong
		var name, artist, en, roman string
		if err := rows.Scan(&s.ID, &s.Number, &name, &artist, &en, &roman, &s.Artist); err != nil {
			return nil, err
		}
		if key := airec.DedupeKey(name, artist); seen[key] {
			continue
		} else {
			seen[key] = true
		}
		s.Title, s.Sub = singTitle(name, en, roman)
		found, alone := artists.find(artist)
		if found != nil {
			s.ArtistSlug = found.Slug
		}
		if s.Artist == "" && alone {
			s.Artist = found.Name
		} else if s.Artist == "" {
			s.Artist = artist
		}
		songs = append(songs, s)
	}
	return songs, rows.Err()
}

const singOriginals = `not coalesce(s.is_mr, false) and not coalesce(s.is_live, false) and `

func popularSing(ctx context.Context, db *sql.DB, artists *singArtists, country string) ([]singSong, error) {
	return singQuery(ctx, db, artists, singPopularMax, singOriginals+`coalesce(s.country, 'KOR') = $1
		order by s.melon_likes desc nulls last, length(s.song_name), s.song_info_id limit $2`, country, singPopularMax*3)
}

func artistSing(ctx context.Context, db *sql.DB, artists *singArtists, a *singArtist) ([]singSong, error) {
	return singQuery(ctx, db, artists, singArtistMax, singOriginals+`string_to_array(lower(replace(`+singArtistSQL+`, ' ', '')), ',') && $1::text[]
		order by s.melon_likes desc nulls last, length(s.song_name), s.song_info_id`, a.Keys)
}

// pickSing returns the songs in the order of ids, leaving out the ones that are gone.
func pickSing(ctx context.Context, db *sql.DB, artists *singArtists, ids []int64) ([]singSong, error) {
	return singQuery(ctx, db, artists, len(ids), `s.song_info_id = any($1::bigint[]) order by array_position($1::bigint[], s.song_info_id)`, ids)
}

func findSing(ctx context.Context, db *sql.DB, artists *singArtists, q string) ([]singSong, error) {
	found, err := findWebSongs(ctx, db, q)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	for _, s := range found {
		ids = append(ids, s.SongID)
	}
	return pickSing(ctx, db, artists, ids)
}

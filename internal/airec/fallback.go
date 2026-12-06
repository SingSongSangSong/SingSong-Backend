package airec

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	year4 = regexp.MustCompile(`(\d{4})년대`)
	year2 = regexp.MustCompile(`(?:^|\D)(\d{2})년대`)
	fill  = []string{"노래", "추천", "해줘", "해주세요", "같은", "비슷한", "좀", "곡", "가수"}
)

type kw struct {
	words []string
	set   func(q *Query, v Vocab)
}

func genre(name string) func(*Query, Vocab) {
	return func(q *Query, v Vocab) {
		for _, g := range v.Genres {
			if g == name {
				q.Genres = append(q.Genres, g)
			}
		}
	}
}
func tag(t string) func(*Query, Vocab) { return func(q *Query, _ Vocab) { q.Tags = append(q.Tags, t) } }
func country(sub string) func(*Query, Vocab) {
	return func(q *Query, v Vocab) {
		for _, c := range v.Countries {
			if strings.Contains(c, sub) {
				q.Country = c
				return
			}
		}
	}
}

var keywords = []kw{
	{[]string{"발라드"}, genre("발라드")}, {[]string{"힙합", "랩"}, genre("랩/힙합")}, {[]string{"락", "록"}, genre("록/메탈")},
	{[]string{"댄스"}, genre("댄스")}, {[]string{"트로트"}, genre("트로트")}, {[]string{"알앤비"}, genre("R&B/Soul")},
	{[]string{"이별", "헤어"}, tag("breakup")}, {[]string{"썸"}, tag("ssum")}, {[]string{"캐롤", "크리스마스"}, tag("carol")},
	{[]string{"축가", "결혼"}, tag("wedding")}, {[]string{"듀엣", "둘이"}, tag("duet")}, {[]string{"비오는"}, tag("rainy")},
	{[]string{"신나는", "떼창", "분위기"}, tag("dance")}, {[]string{"명곡", "옛날"}, tag("classics")},
	{[]string{"고음"}, func(q *Query, _ Vocab) { q.Vocal = "high" }}, {[]string{"저음"}, func(q *Query, _ Vocab) { q.Vocal = "low" }},
	{[]string{"쉬운", "쉽게", "편하게"}, func(q *Query, _ Vocab) { q.Difficulty = "easy" }},
	{[]string{"어려운", "고난도"}, func(q *Query, _ Vocab) { q.Difficulty = "hard" }},
	{[]string{"남자", "남성"}, func(q *Query, _ Vocab) { q.Gender = "male" }},
	{[]string{"여자", "여성"}, func(q *Query, _ Vocab) { q.Gender = "female" }},
	{[]string{"혼성"}, func(q *Query, _ Vocab) { q.Gender = "mixed" }},
	{[]string{"요즘", "최신", "최근"}, func(q *Query, _ Vocab) { q.YearFrom = time.Now().Year() - 3 }},
	{[]string{"인기", "유행", "차트", "핫한"}, func(q *Query, _ Vocab) { q.Popular = true }},
	{[]string{"엠알", "MR", "mr"}, func(q *Query, _ Vocab) { q.WantMR = true }},
	{[]string{"라이브"}, func(q *Query, _ Vocab) { q.WantLive = true }},
	{[]string{"일본", "J-POP"}, country("일본")}, {[]string{"팝송", "해외"}, country("해외")},
}

var (
	// short keywords match only a whole token (or token + particle), never inside a word.
	shortKW   = map[string]bool{"랩": true, "락": true, "록": true, "썸": true, "mr": true}
	particles = map[string]bool{"노래": true, "이": true, "가": true, "은": true, "는": true, "을": true, "를": true, "로": true}
	fillSufx  = []string{"노래", "추천", "해줘", "해주세요"}
)

func kwMatch(tok, w string) bool {
	tok, w = strings.ToLower(tok), strings.ToLower(w)
	if !shortKW[w] {
		return strings.Contains(tok, w)
	}
	return tok == w || (strings.HasPrefix(tok, w) && particles[tok[len(w):]])
}

// ParseFallback never fails: unknown words just leave the Query empty. db may be nil.
// Songs are not looked up by title (shortcut: add a song_name similarity match if artist-only misses prove common).
func ParseFallback(ctx context.Context, db *sql.DB, v Vocab, text string) Query {
	var q Query
	rest := strings.ReplaceAll(Normalize(text), "비 오는", "비오는")
	for _, re := range []*regexp.Regexp{year4, year2} {
		if m := re.FindStringSubmatch(rest); m != nil {
			n, _ := strconv.Atoi(m[1])
			if len(m[1]) == 2 {
				n += 2000
				if n > 2029 {
					n -= 100
				}
			}
			q.YearFrom, q.YearTo = n, n+9
			rest = strings.Replace(rest, m[0], " ", 1)
			break
		}
	}
	var plain, bare []string // plain: fillers removed; bare: keywords removed too
	for _, tok := range strings.Fields(rest) {
		if slices.Contains(fill, tok) {
			continue
		}
		for _, f := range fillSufx {
			if len(tok) > len(f) && strings.HasSuffix(tok, f) {
				tok = strings.TrimSuffix(tok, f)
				break
			}
		}
		plain = append(plain, tok)
		if !slices.ContainsFunc(keywords, func(k kw) bool {
			return slices.ContainsFunc(k.words, func(w string) bool { return kwMatch(tok, w) })
		}) {
			bare = append(bare, tok)
		}
	}
	artist, exact := "", false
	if db != nil {
		cands := []string{strings.Join(plain, " ")}
		if b := strings.Join(bare, " "); b != cands[0] {
			cands = append(cands, b)
		}
		for _, c := range cands {
			if c == "" {
				continue
			}
			var name string
			err := db.QueryRowContext(ctx, `select artist_name, lower(artist_name) = lower($1) from song_info
				where deleted_at is null and (lower(artist_name) = lower($1) or similarity(artist_name, $1) > 0.4)
				order by (lower(artist_name) = lower($1)) desc, similarity(artist_name, $1) desc limit 1`, c).Scan(&name, &exact)
			if err == nil {
				artist = name
				q.Artists = []string{name}
				break
			}
		}
	}
	for _, k := range keywords {
		for _, w := range k.words {
			if exact && strings.Contains(strings.ToLower(artist), strings.ToLower(w)) {
				continue
			}
			if slices.ContainsFunc(plain, func(tok string) bool { return kwMatch(tok, w) }) {
				k.set(&q, v)
				break
			}
		}
	}
	return q
}

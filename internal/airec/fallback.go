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
	// a negation right after the artist's name turns "X 노래" into "not X"; a likeness word also makes X the reference.
	negation = regexp.MustCompile(`말고|빼고|제외|아닌|아니고`)
	likeness = regexp.MustCompile(`비슷|같은|스타일|느낌|분위기|처럼`)
)

type kw struct {
	words []string
	set   func(q *Query, v Vocab)
}

// genre matches a vocab genre or one part of it: prod has "성인가요/트로트", not "트로트".
func genre(name string) func(*Query, Vocab) {
	return func(q *Query, v Vocab) {
		for _, g := range v.Genres {
			if g == name || slices.Contains(strings.Split(g, "/"), name) {
				q.Genres = append(q.Genres, g)
			}
		}
	}
}
func tag(t string) func(*Query, Vocab) { return func(q *Query, _ Vocab) { q.Tags = append(q.Tags, t) } }

// country picks the first vocab value in names (the crawler writes KOR/ENG/JPN, older data may use words).
// shortcut: Query.Country holds one value, so only one of several matching codes is used.
func country(names ...string) func(*Query, Vocab) {
	return func(q *Query, v Vocab) {
		for _, c := range v.Countries {
			if slices.Contains(names, c) {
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
	{[]string{"일본", "J-POP"}, country("JPN", "일본")}, {[]string{"팝송", "해외"}, country("ENG", "해외", "외국")},
}

var (
	// short keywords match only a whole token (or token + particle), never inside a word.
	// gender words too: "여자친구" is not "여자".
	shortKW = map[string]bool{"랩": true, "락": true, "록": true, "썸": true, "mr": true,
		"남자": true, "남성": true, "여자": true, "여성": true}
	particles = map[string]bool{"노래": true, "이": true, "가": true, "은": true, "는": true, "을": true, "를": true, "로": true, "의": true}
	// everyday words and interjections that are also artist names ("오늘 너무 우울해" is not the artist 오늘, "흠 나 빅뱅" not 흠).
	everyday = []string{"오늘", "지금", "너무", "그냥", "진짜", "정말", "우리", "사랑", "하루", "밤", "날", "비", "봄", "여름", "가을", "겨울",
		"흠", "음", "헐", "아", "나", "저", "그", "혹시"}
	fillSufx = []string{"노래", "추천", "해줘", "해주세요"}
	// "여자친구랑 헤어진", "여자친구한테 불러줄": a person, not the group 여자친구 (unless a likeness word follows).
	personWord = regexp.MustCompile(`^(여자친구|남자친구|친구|엄마|아빠)(랑|이랑|하고|한테|에게|와|과)$`)
)

// artistAlias maps the Korean names people type to the DB names of artists filed only in Latin letters (most liked first).
// shortcut: hand-kept top ~50 by Melon likes, no spaces in keys; add a name when a fallback search misses one.
var artistAlias = map[string]string{
	"아이유": "IU", "지드래곤": "G-DRAGON", "비투비": "BTOB", "뉴진스": "NewJeans", "십센치": "10CM", "엑소": "EXO",
	"엠씨더맥스": "MC THE MAX", "디피알라이브": "DPR LIVE", "헌트릭스": "HUNTR/X", "보이넥스트도어": "BOYNEXTDOOR",
	"엔시티드림": "NCT DREAM", "케이윌": "K.Will", "더넛츠": "The Nuts", "애쉬아일랜드": "ASH ISLAND", "큐더블유이알": "QWER",
	"엔시티127": "NCT 127", "이마세": "imase", "뷔": "V", "올데이프로젝트": "ALLDAY PROJECT", "피프티피프티": "FIFTY FIFTY",
	"포티": "40", "엔하이픈": "ENHYPEN", "사자보이즈": "Saja Boys", "포맨": "4MEN", "라이즈": "RIIZE", "브이오에스": "V.O.S",
	"지오디": "god", "키스오브라이프": "KISS OF LIFE", "테이": "tei", "투애니원": "2NE1", "웨이브투어스": "wave to earth",
	"플레이브": "PLAVE", "지올팍": "Zior Park", "에이오에이": "AOA", "투피엠": "2PM", "베이비몬스터": "BABYMONSTER",
	"플라이투더스카이": "Fly To The Sky", "더네임": "The Name", "에이트": "8Eight", "제이홉": "j-hope", "트레저": "TREASURE",
	"비원에이포": "B1A4", "슈퍼엠": "SuperM", "에이치오티": "H.O.T", "엔시티위시": "NCT WISH", "엑시드": "EXID",
	"트와이스": "TWICE", "세븐틴": "SEVENTEEN", "에스파": "aespa", "아이브": "IVE", "르세라핌": "LE SSERAFIM",
}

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
	var toks []string // pg_trgm is blind to Hangul under the C ctype: each token (and token minus a particle) is tried exactly
	for _, t := range bare {
		ts := []string{t}
		if r := []rune(t); len(r) > 2 && strings.ContainsRune("의이가을를과와은는도랑", r[len(r)-1]) {
			ts = append(ts, string(r[:len(r)-1]))
		}
		for _, t := range ts {
			if !slices.Contains(everyday, t) && !likeness.MatchString(t) && !negation.MatchString(t) { // "스타일" is an artist too
				toks = append(toks, t)
			}
		}
	}
	artist, exact := "", false
	if db != nil { // artists come only from non-keyword words: "신나는" is a mood, not the artist 신나
		if name, ex, ok := lookupArtist(ctx, db, strings.Join(bare, " ")); ok {
			artist, exact = name, ex
			q.Artists = []string{name}
		} else if names := exactArtists(ctx, db, toks); len(names) > 0 {
			artist, exact = names[0], true
			q.Artists = names[:1]
		}
	}
	low, lowArtist := strings.ToLower(rest), strings.ToLower(artist)
	if artist != "" && !likeness.MatchString(rest) && slices.ContainsFunc(strings.Fields(low), func(t string) bool {
		return strings.HasPrefix(t, lowArtist) && personWord.MatchString(t)
	}) {
		artist, exact, q.Artists = "", false, nil
	}
	switch {
	case artist == "":
	case negatedArtist(low, lowArtist):
		q.Artists, q.ExcludeArtists = nil, []string{artist}
		if likeness.MatchString(rest) {
			q.LikeArtists = []string{artist}
		}
	case !likeness.MatchString(rest):
	default: // artist was found, so db is set
		if song := namedSong(ctx, db, artist, strings.ReplaceAll(strings.ToLower(strings.Join(plain, " ")), lowArtist, " ")); song != "" {
			q.Artists, q.Songs = nil, []SongRef{{song, artist}} // "빅뱅의 뱅뱅뱅과 비슷한": the song is the reference, never recommended back
		} else if followedBy(low, lowArtist, likeness, 3) { // "성시경 스타일", "장덕철 노을 vos와 비슷한": like them, not only their songs
			q.Artists, q.LikeArtists = nil, []string{artist}
			for _, n := range exactArtists(ctx, db, toks) {
				if len(q.LikeArtists) < 3 && !slices.Contains(q.LikeArtists, n) {
					q.LikeArtists = append(q.LikeArtists, n)
				}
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

// lookupArtist finds the DB artist for name: exact (case-insensitive) first, then trigram similarity.
func lookupArtist(ctx context.Context, db *sql.DB, name string) (artist string, exact, ok bool) {
	if name == "" {
		return
	}
	err := db.QueryRowContext(ctx, `select artist_name, lower(artist_name) = lower($1) from song_info
		where deleted_at is null and (lower(artist_name) = lower($1) or similarity(artist_name, $1) > 0.4)
		order by (lower(artist_name) = lower($1)) desc, similarity(artist_name, $1) desc limit 1`, name).Scan(&artist, &exact)
	return artist, exact, err == nil
}

// namedSong returns the artist's song whose title appears in text, the longest when several do; "" when none.
func namedSong(ctx context.Context, db *sql.DB, artist, text string) string {
	rows, err := db.QueryContext(ctx, `select distinct song_name from song_info where artist_name = $1 and deleted_at is null`, artist)
	if err != nil {
		return ""
	}
	defer rows.Close()
	t, best, bestLen := squash(text), "", 1 // one-letter titles match by accident
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			if k := squash(n); len([]rune(k)) > bestLen && strings.Contains(t, k) {
				best, bestLen = n, len([]rune(k))
			}
		}
	}
	return best
}

// exactArtists returns the DB artists matching toks (case-insensitive, exact), in token order. A token also matches
// through artistAlias ("뉴진스" → NewJeans) and the Korean in parentheses ("아이브" → IVE(아이브), the shortest such name).
func exactArtists(ctx context.Context, db *sql.DB, toks []string) []string {
	var keys []string
	for _, t := range toks {
		keys = append(keys, strings.ToLower(t))
		if a, ok := artistAlias[t]; ok {
			keys = append(keys, strings.ToLower(a))
		}
	}
	rows, err := db.QueryContext(ctx, `select artist_name, k from (
			select artist_name, unnest(array[lower(artist_name), substring(artist_name from '\(([가-힣]+)\)')]) k from song_info where deleted_at is null
		) a where k = any($1) group by 1, 2 order by length(artist_name) desc`, keys)
	if err != nil {
		return nil
	}
	defer rows.Close()
	found := map[string]string{}
	for rows.Next() {
		var n, k string
		if rows.Scan(&n, &k) == nil {
			found[k] = n // longest first, so the shortest name wins
		}
	}
	var out []string
	for _, k := range keys {
		if n, ok := found[k]; ok && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// resolveArtists maps Gemini's artist names to DB names and drops the ones the DB does not know. db may be nil.
func resolveArtists(ctx context.Context, db *sql.DB, names []string) []string {
	if db == nil {
		return names
	}
	var out []string
	for _, n := range names {
		name, _, ok := lookupArtist(ctx, db, n)
		if !ok && n != "" { // prod files singers as "빅뱅/BIGBANG" and trigrams miss Hangul: match one "/" part exactly
			ok = db.QueryRowContext(ctx, `select artist_name from song_info where deleted_at is null
				and exists (select 1 from unnest(string_to_array(lower(artist_name), '/')) p where trim(p) = lower($1))
				order by coalesce(tj_score,0) + popularity desc limit 1`, n).Scan(&name) == nil
		}
		if !ok && n != "" {
			if found := exactArtists(ctx, db, []string{n}); len(found) > 0 { // "뉴진스" → NewJeans, "아이브" → IVE(아이브)
				name, ok = found[0], true
			}
		}
		if ok && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// negatedArtist: a negation must sit in the two words after some mention of the name ("빅뱅은 아닌", "빅뱅 말고"), so
// "아이유 노래 중 이별 말고" keeps 아이유. A name matched by trigram is not in the text; then any negation counts.
func negatedArtist(low, artist string) bool { return followedBy(low, artist, negation, 2) }

// followedBy reports whether re matches within the n words after some mention of artist (anywhere, if it is not in low).
func followedBy(low, artist string, re *regexp.Regexp, n int) bool {
	if !strings.Contains(low, artist) {
		return re.MatchString(low)
	}
	parts := strings.Split(low, artist)
	for _, after := range parts[1:] {
		next := strings.Fields(after)
		if re.MatchString(strings.Join(next[:min(len(next), n)], " ")) {
			return true
		}
	}
	return false
}

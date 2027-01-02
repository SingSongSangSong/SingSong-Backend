package airec

import (
	"cmp"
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

// kpop is a kind of music, though song_info also has a singer filed as K-POP.
var kpop = regexp.MustCompile(`(?i)k[- ]?pop|케이팝`)

// groupWords: girl or boy groups in Korean and the app's other languages, and "upbeat" in the latter.
// shortcut: only what foreign members ask for most; add a word when the plain search misreads one.
var groupWords = []struct {
	re  *regexp.Regexp
	set func(q *Query)
}{
	{regexp.MustCompile(`(?i)걸그룹|여돌|여자 ?아이돌|girl ?group|nhóm nữ|เกิร์ลกรุ๊ป|女[团團]|ガールズグループ`), func(q *Query) { q.Gender = "female" }},
	{regexp.MustCompile(`(?i)보이그룹|남돌|남자 ?아이돌|boy ?(group|band)|nhóm nam|บอยกรุ๊ป|บอยแบนด์|男[团團]|ボーイズグループ`), func(q *Query) { q.Gender = "male" }},
	{regexp.MustCompile(`(?i)\b(upbeat|seru)\b|sôi động|สนุก|[欢歡輕轻]快|ノリ`), func(q *Query) { q.Tags = append(q.Tags, "dance") }},
}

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

// artistAlias maps the names people type to the DB name of an artist filed only in the other language, both ways.
// Song search (the whole text is the name) and the AI fallback (one word of a sentence) share it, so leave out words
// that are common in Korean sentences ("산이", "토일", "hot").
// shortcut: hand-kept popular artists, keys in lower case without spaces; add a name when a search misses one.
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
	"스키즈": "스트레이 키즈", "소시": "소녀시대", "여자아이들": "(여자)아이들", "볼사": "볼빨간사춘기", "투바투": "투모로우바이투게더", "에스지워너비": "SG워너비",
	"엔시티": "NCT", "엔시티유": "NCT U", "에프티아일랜드": "FT Island", "투에이엠": "2AM", "포미닛": "4minute", "더블에스501": "SS501",
	"갓세븐": "GOT7", "케이씨엠": "KCM", "에스이에스": "S.E.S", "왁스": "WAX", "비엠케이": "BMK", "더원": "The One", "피에이치원": "pH-1",
	"식케이": "Sik-K", "버벌진트": "Verbal Jint", "더콰이엇": "The Quiett", "슈프림팀": "Supreme Team", "비에이피": "B.A.P",
	"엠씨스나이퍼": "MC Sniper", "mc스나이퍼": "MC Sniper", "디제이디오씨": "DJ DOC", "디제이덕": "DJ DOC", "유키스": "U-KISS",
	"엔알지": "NRG", "엠투엠": "M TO M", "스윗소로우": "Sweet Sorrow", "라디": "Ra.D", "바비킴": "Bobby Kim", "영케이": "Young K",
	"알엠": "RM", "어거스트디": "Agust D", "비아이": "B.I", "소코도모": "sokodomo", "요아소비": "YOASOBI", "크래비티": "CRAVITY",
	"엑스디너리히어로즈": "Xdinary Heroes", "엑디즈": "Xdinary Heroes", "케플러": "Kep1er", "제이와이제이": "JYJ", "씨엘": "CL",
	"씨엘씨": "CLC", "세카이노오와리": "SEKAI NO OWARI", "원오크록": "ONE OK ROCK", "킹누": "King Gnu", "에이머": "Aimer",
	"바운디": "Vaundy", "스파이에어": "SPYAIR", "웨이션브이": "WayV", "mc더맥스": "MC THE MAX", "지디": "G-DRAGON",
	"찰리푸스": "Charlie Puth", "에드시런": "Ed Sheeran", "라우브": "Lauv", "아리아나그란데": "Ariana Grande",
	"저스틴비버": "Justin Bieber", "빌리아일리시": "Billie Eilish", "앤마리": "Anne-Marie", "마룬5": "Maroon 5",
	"마룬파이브": "Maroon 5", "브루노마스": "Bruno Mars", "시아": "Sia", "테일러스위프트": "Taylor Swift", "트로이시반": "Troye Sivan",
	"샘스미스": "Sam Smith", "아델": "Adele", "이매진드래곤스": "Imagine Dragons", "머라이어캐리": "Mariah Carey",
	"앨런워커": "Alan Walker", "콜드플레이": "Coldplay", "포스트말론": "Post Malone", "해리스타일스": "Harry Styles",
	"션멘데스": "Shawn Mendes", "두아리파": "Dua Lipa", "오아시스": "Oasis", "퀸": "Queen", "위켄드": "The Weeknd", "어셔": "Usher",
	"메간트레이너": "Meghan Trainor", "마이클잭슨": "Michael Jackson", "원리퍼블릭": "OneRepublic", "그린데이": "Green Day",
	"카밀라카베요": "Camila Cabello", "라디오헤드": "Radiohead", "아비치": "Avicii", "레이디가가": "Lady Gaga",
	"올리비아로드리고": "Olivia Rodrigo", "사브리나카펜터": "Sabrina Carpenter", "제이슨므라즈": "Jason Mraz", "케이티페리": "Katy Perry",
	"에이브릴라빈": "Avril Lavigne", "원디렉션": "One Direction", "셀레나고메즈": "Selena Gomez", "비욘세": "Beyonce",
	"리한나": "Rihanna", "비틀즈": "Beatles", "아바": "ABBA", "웨스트라이프": "Westlife", "본조비": "Bon Jovi",
	"휘트니휴스턴": "Whitney Houston", "셀린디온": "Celine Dion", "엘튼존": "Elton John", "에미넴": "Eminem",
	"린킨파크": "Linkin Park", "스티비원더": "Stevie Wonder", "핏불": "Pitbull", "요네즈켄시": "米津玄師", "아이묭": "あいみょん",
	"라르크앙시엘": "L'Arc~en~Ciel", "래드윔프스": "RADWIMPS", "유우리": "優里", "오피셜히게단디즘": "Official髭男dism", "히게단": "Official髭男dism",
	"미세스그린애플": "Mrs. GREEN APPLE", "백넘버": "back number", "요루시카": "ヨルシカ", "츠키": "tuki.", "시이나링고": "椎名林檎",
	"호시노겐": "星野源", "나토리": "なとり", "크리피넛츠": "Creepy Nuts", "크리피너츠": "Creepy Nuts", "우타다히카루": "宇多田ヒカル",
	"bts": "방탄소년단", "blackpink": "블랙핑크", "bigbang": "빅뱅", "day6": "데이식스", "redvelvet": "레드벨벳", "txt": "투모로우바이투게더",
	"tomorrowxtogether": "투모로우바이투게더", "straykids": "스트레이 키즈", "seventeen": "세븐틴", "twice": "트와이스",
	"mamamoo": "마마무", "shinee": "샤이니", "superjunior": "슈퍼주니어", "snsd": "소녀시대", "girls'generation": "소녀시대",
	"wannaone": "워너원", "monstax": "몬스타엑스", "theboyz": "더보이즈", "infinite": "인피니트", "apink": "에이핑크",
	"ohmygirl": "오마이걸", "gfriend": "여자친구", "izone": "아이즈원", "blockb": "블락비", "zico": "지코", "psy": "싸이",
	"crush": "크러쉬", "heize": "헤이즈", "zion.t": "자이언티", "taeyeon": "태연", "n.flying": "엔플라잉", "nflying": "엔플라잉",
	"ateez": "에이티즈", "astro": "아스트로", "vixx": "빅스", "wondergirls": "원더걸스", "ioi": "아이오아이", "fromis9": "프로미스나인",
	"fromis_9": "프로미스나인", "beast": "비스트", "epikhigh": "에픽하이", "nell": "넬", "hyukoh": "혁오", "nuest": "뉴이스트",
	"nu'est": "뉴이스트", "sistar": "씨스타", "kara": "카라", "wjsn": "우주소녀", "lovelyz": "러블리즈", "jungkook": "정국",
	"sunmi": "선미", "chungha": "청하", "paulkim": "폴킴", "jannabi": "잔나비", "davichi": "다비치", "melomance": "멜로망스",
	"shinhwa": "신화", "sechskies": "젝스키스", "boa": "보아", "loona": "이달의 소녀", "gidle": "(여자)아이들", "g-idle": "(여자)아이들",
	"(g)i-dle": "(여자)아이들", "sgwannabe": "SG워너비", "teentop": "틴탑", "ses": "S.E.S", "vos": "V.O.S",
	"kwill": "K.Will", "gd": "G-DRAGON", "악동뮤지션": "AKMU", "악뮤": "AKMU", "tvxq": "동방신기",
}

// ArtistAlias returns the DB name for a typed artist name filed in the other language, or "".
func ArtistAlias(name string) string {
	return artistAlias[strings.ToLower(strings.Join(strings.Fields(name), ""))]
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
	if kpop.MatchString(rest) {
		country("KOR")(&q, v)
		rest = kpop.ReplaceAllString(rest, " ")
	}
	for _, w := range groupWords {
		if at := w.re.FindStringIndex(rest); at != nil {
			if not := negation.FindStringIndex(strings.TrimSpace(rest[at[1]:])); not == nil || not[0] > 0 { // "걸그룹 말고"
				w.set(&q)
			}
			rest = w.re.ReplaceAllString(rest, " ")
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
		if a := ArtistAlias(t); a != "" {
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
	if len(names) == 0 {
		return nil
	}
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	names = slices.DeleteFunc(withUnits(names), func(n string) bool { return kpop.FindString(n) == n }) // also drops ""
	main := mainArtists(ctx, db, names)
	for _, n := range names {
		if len(main[artistKey(n)]) > 0 {
			for _, a := range main[artistKey(n)] {
				add(a)
			}
			continue
		}
		name, exact, ok := lookupArtist(ctx, db, n)
		if !exact && n != "" && !hangul.MatchString(n) { // "SOONSOONHEE" is filed as 순순희; a lookalike name must not win over it
			if db.QueryRowContext(ctx, `select s.artist_name from song_foreign_name f join song_info s using (song_info_id)
				where lower(f.artist_en) = lower($1) and s.deleted_at is null
				group by 1 order by sum(coalesce(s.melon_likes, 0)) desc, 1 limit 1`, n).Scan(&name) == nil {
				ok = true
			}
		}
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
		if ok {
			add(name)
		}
	}
	return out
}

// artistUnits are teams that song_info files only under their units.
var artistUnits = map[string][]string{"NCT": {"NCT 127", "NCT DREAM", "NCT U", "NCT WISH", "NCT 도재정"}}

func withUnits(names []string) (out []string) {
	for _, n := range names {
		team := strings.ToUpper(cmp.Or(ArtistAlias(n), strings.TrimSpace(n)))
		if units := artistUnits[team]; units != nil {
			out = append(out, units...)
		} else {
			out = append(out, n)
		}
	}
	return
}

// artistKey folds a whole singer name, brackets included: "F(X)" is "fx", never "f".
func artistKey(name string) string {
	return squash(strings.NewReplacer("(", "", ")", "", "[", "", "]", "", "{", "", "}", "").Replace(name))
}

// mainArtists finds the DB names of singers by artistKey. One singer is filed as "위너(WINNER)", under two spellings
// (IVE and IVE(아이브)) or by an English name, so the entries with the most Melon likes win: the top one and any with a
// tenth of its likes. A Hangul name in brackets counts only when nothing else matches, as it can be the singer's group;
// so do entries for one song with a guest, "지코(Feat.IU)".
func mainArtists(ctx context.Context, db *sql.DB, names []string) map[string][]string {
	typed := map[string][]string{} // folded spelling → keys of the names that may be meant
	var keys []string
	for _, n := range names {
		if artistKey(n) == "" {
			continue
		}
		// an English name must match to the letter: NO:EL is not 노을 (Noel)
		for _, k := range []string{artistKey(n), artistKey(ArtistAlias(n)), "en:" + strings.ToLower(strings.Join(strings.Fields(n), ""))} {
			if k != "" {
				typed[k] = append(typed[k], artistKey(n))
				keys = append(keys, k)
			}
		}
	}
	type entry struct {
		name  string
		tier  int
		likes float64
	}
	var k string
	var e entry
	found := map[string][]entry{}
	const fold = `lower(regexp_replace(artist_name, '[[:space:][:punct:]]', '', 'g'))`
	err := scan(ctx, db, `with a as materialized (select artist_name, sum(coalesce(melon_likes, 0))::float8 likes from song_info where deleted_at is null group by 1)
		select k, artist_name, min(tier), max(likes) from (
			select k, artist_name, tier, likes from a, lateral (values (`+fold+`, 1), (`+sqlKey("artist_name")+`, case when artist_name ~* '\((feat|with|prod|narr|vocal|duet)' then 3 else 1 end),
				(lower(substring(artist_name from '\(([가-힣]+)\)')), 2)) v(k, tier) where k = any($1)
			union all select 'en:' || lower(replace(f.artist_en, ' ', '')), a.artist_name, 1, a.likes
				from song_foreign_name f join song_info s using (song_info_id) join a using (artist_name)
				where s.deleted_at is null and 'en:' || lower(replace(f.artist_en, ' ', '')) = any($1)) m
		group by 1, 2 order by 3, 4 desc, 2`, []any{keys}, func() []any { return []any{&k, &e.name, &e.tier, &e.likes} }, func() {
		for _, n := range typed[k] {
			found[n] = append(found[n], e)
		}
	})
	if err != nil {
		return nil // the caller then looks each name up by itself
	}
	out := map[string][]string{}
	for n, es := range found {
		slices.SortStableFunc(es, func(a, b entry) int { return cmp.Or(a.tier-b.tier, cmp.Compare(b.likes, a.likes)) })
		for _, x := range es {
			if x.tier == es[0].tier && x.likes*10 >= es[0].likes && !slices.Contains(out[n], x.name) {
				out[n] = append(out[n], x.name)
			}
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

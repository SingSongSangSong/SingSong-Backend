package airec

import (
	"math"
	"math/rand"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type Candidate struct {
	SongInfoID                            int64
	Title, Artist, Genre, Gender, Country string
	Year                                  int
	Tags                                  []string
	IsMR, IsLive                          bool
	TJ, MelonLikes, Actions, GroupActions float64
	Sim, SeedSim, PersonalSim             float64 // -1 means none
	EasyReviews, HardReviews              int
	CondMatched, CondTotal                int
	HardMiss                              bool // misses a hard condition (artist, gender, year, genre, MR/live, country)
	SeedTitle                             string
	Taste                                 float64 // 0..1, how well it suits the member; set by ScoreAll
}

// KnownMinLikes is the Melon-likes floor for "a song most people know"; raise it if members see too many unfamiliar songs.
const KnownMinLikes = 10000

// Foreign reports whether c is a pop (ENG) or J-pop (JPN) song. Genre decides only when the country is missing:
// Korean versions of K-pop songs are filed as KOR with genre POP or J-POP.
func Foreign(c Candidate) bool {
	if c.Country != "" {
		return c.Country == "ENG" || c.Country == "JPN"
	}
	return slices.ContainsFunc(strings.Split(c.Genre, ","), popGenre)
}

func popGenre(g string) bool { g = strings.TrimSpace(g); return g == "POP" || g == "J-POP" }

// Known reports whether c clears the KnownMinLikes floor.
func Known(c Candidate) bool { return c.MelonLikes >= KnownMinLikes }

type Pref struct {
	VocalRange string // high|mid|low|""
	PreferEasy *bool
	Tags       []string // 취향 태그(TagLabel 키), 없으면 nil
	SingGender string   // 주로 부르는 노래 male|female|any|"" (안 고름)
}

// EffectiveSingGender is the chosen sing gender, else the account gender (MALE/FEMALE); "" when neither is known.
func (p Pref) EffectiveSingGender(tokenGender string) string {
	if p.SingGender != "" {
		return p.SingGender
	}
	return map[string]string{"MALE": "male", "FEMALE": "female"}[strings.ToUpper(tokenGender)]
}

// SingGenderOK filters only when want is male or female: that gender and 혼성 pass, the other and unknown do not.
func SingGenderOK(want, artistGender string) bool {
	if want != "male" && want != "female" {
		return true
	}
	return artistGender == genderName[want] || artistGender == genderName["mixed"]
}

type Scored struct {
	Candidate
	Score   float64
	Reasons []string
	Named   bool // Ask only: the title the member typed, shown first
}

func norm(x, max float64) float64 {
	if max <= 0 {
		return 0
	}
	return x / max
}

func ScoreAll(q Query, p Pref, cs []Candidate) []Scored {
	var mTJ, mMelon, mAct, mGrp float64
	for _, c := range cs {
		mTJ, mMelon = math.Max(mTJ, c.TJ), math.Max(mMelon, math.Log1p(c.MelonLikes))
		mAct, mGrp = math.Max(mAct, c.Actions), math.Max(mGrp, c.GroupActions)
	}
	wMatch, wPop := 0.5, 0.1 // popularity only breaks ties; KnownMinLikes already keeps songs familiar
	if q.Popular {
		wMatch, wPop = 0.35, 0.45
	}
	out := make([]Scored, len(cs))
	for i, c := range cs {
		sim := math.Max(math.Max(c.Sim, c.SeedSim), 0)
		match := sim
		if c.CondTotal > 0 {
			match = 0.6*float64(c.CondMatched)/float64(c.CondTotal) + 0.4*sim
		}
		nTJ := norm(c.TJ, mTJ)
		pop := 0.4*nTJ + 0.2*norm(math.Log1p(c.MelonLikes), mMelon) + 0.25*norm(c.Actions, mAct) + 0.15*norm(c.GroupActions, mGrp)
		bonus := 0.0
		if q.Gender == "" && (p.SingGender == "male" || p.SingGender == "female") && SingGenderOK(p.SingGender, c.Gender) {
			bonus = 0.03 // nudges ties toward songs the member can sing; never outweighs a stated condition
		}
		if !Known(c) {
			if slices.Contains(q.Artists, c.Artist) {
				bonus -= 0.3 // a named artist's B-sides come after their known songs but before other artists' filler
			} else {
				bonus -= 1 // lesser-known songs only fill in after every known one
			}
		}
		if c.HardMiss {
			bonus -= 1 // ...and a known song that misses a hard condition never jumps a lesser-known true match
		}
		c.Taste = personal(q, p, c)
		out[i] = Scored{c, wMatch*match + wPop*pop + 0.2*c.Taste + bonus, reasons(q, c, pop, nTJ), false}
	}
	return out
}

func personal(q Query, p Pref, c Candidate) float64 {
	var vals []float64
	if q.Vocal == "" && p.VocalRange != "" {
		hi, lo := slices.Contains(c.Tags, "high"), slices.Contains(c.Tags, "low")
		ok := p.VocalRange == "high" && hi || p.VocalRange == "low" && lo || p.VocalRange == "mid" && !hi && !lo
		vals = append(vals, b2f(ok))
	}
	if n := c.EasyReviews + c.HardReviews; q.Difficulty == "" && p.PreferEasy != nil && *p.PreferEasy && n >= 3 {
		vals = append(vals, float64(c.EasyReviews)/float64(n))
	}
	if c.PersonalSim >= 0 {
		vals = append(vals, c.PersonalSim)
	}
	if len(vals) == 0 {
		return 0.5
	}
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// seedReason picks 과/와 by whether the title's last syllable has a final consonant.
func seedReason(title string) string {
	r := []rune(title)
	p := "와"
	if n := len(r); n > 0 && r[n-1] >= 0xAC00 && r[n-1] <= 0xD7A3 && (r[n-1]-0xAC00)%28 != 0 {
		p = "과"
	}
	return title + p + " 비슷"
}

var genderWord = map[string]string{"male": "남자", "female": "여자", "mixed": "혼성"}

// reasons lists labels in fixed rule order and keeps the first 3.
func reasons(q Query, c Candidate, pop, nTJ float64) []string {
	var r []string
	if c.SeedSim >= 0.75 && c.SeedTitle != "" {
		r = append(r, seedReason(c.SeedTitle))
	}
	if pop >= 0.6 {
		r = append(r, "인기")
	}
	if c.TJ > 0 && nTJ >= 0.5 {
		r = append(r, "요즘 차트")
	}
	if n := c.EasyReviews + c.HardReviews; n >= 3 && float64(c.EasyReviews)/float64(n) >= 0.6 {
		r = append(r, "쉬움")
	}
	if slices.Contains(c.Tags, "high") {
		r = append(r, "고음")
	} else if slices.Contains(c.Tags, "low") {
		r = append(r, "저음")
	}
	var g []string
	if st, ok := genderCheck(q, c); st && ok {
		g = append(g, genderWord[q.Gender])
	}
	if _, hit := genreCheck(q, c); hit != "" {
		g = append(g, hit)
	}
	if len(g) > 0 {
		r = append(r, strings.Join(g, " "))
	}
	for _, t := range q.Tags {
		if slices.Contains(c.Tags, t) && TagLabel[t] != "" {
			r = append(r, TagLabel[t])
			break
		}
	}
	if st, ok := yearCheck(q, c); st && ok {
		r = append(r, strconv.Itoa(c.Year/10*10)+"년대")
	}
	return r[:min(len(r), 3)]
}

var bracketed = regexp.MustCompile(`[(\[{（][^)\]}）]*[)\]}）]`)

// DedupeKey: same song = same key (case, spaces, symbols, bracketed parts ignored).
func DedupeKey(title, artist string) string {
	f := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
				return -1
			}
			return unicode.ToLower(r)
		}, bracketed.ReplaceAllString(s, ""))
	}
	return f(title) + "|" + f(artist)
}

// Select sorts by score, shuffles runs of near-equal scores, then dedupes and caps per artist (artists named in the query are uncapped).
func Select(scored []Scored, n int, rnd *rand.Rand, artists []string) []Scored {
	s := slices.Clone(scored)
	sort.SliceStable(s, func(i, j int) bool { return s[i].Score > s[j].Score })
	for i := 0; i < len(s) && rnd != nil; {
		j := i + 1
		for j < len(s) && s[i].Score-s[j].Score <= 0.05 {
			j++
		}
		g := s[i:j]
		rnd.Shuffle(len(g), func(a, b int) { g[a], g[b] = g[b], g[a] })
		i = j
	}
	seen, perArtist := map[string]bool{}, map[string]int{}
	named := max(3, (n+len(artists)-1)/max(len(artists), 1)) // named artists share the list
	var out []Scored
	for _, c := range s {
		k := DedupeKey(c.Title, c.Artist)
		if len(out) >= n || seen[k] || perArtist[c.Artist] >= map[bool]int{true: named, false: 3}[slices.Contains(artists, c.Artist)] {
			continue
		}
		seen[k] = true
		perArtist[c.Artist]++
		out = append(out, c)
	}
	return out
}

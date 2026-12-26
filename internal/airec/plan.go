package airec

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	maxCount  = 20
	maxTitles = 30
)

const planTimeout = 5 * time.Second

// Plan is how the AI understood a question: the conditions hold for the whole question, the rest says where to look.
type Plan struct {
	Understood  string    `json:"understood"`
	Count       int       `json:"count"`
	Cond        Query     `json:"cond"`
	ExcludeTags []string  `json:"excludeTags,omitempty"` // moods the member does not want
	Fame        string    `json:"fame,omitempty"`        // everyone|hidden|""
	Mine        string    `json:"mine,omitempty"`        // keep|sung: only the member's own songs; similar: songs like them; "" elsewhere
	Like        bool      `json:"like,omitempty"`        // the named song is only a reference: leave it out
	New         bool      `json:"new,omitempty"`         // leave out songs the member already keeps or sang
	Titles      []SongRef `json:"titles,omitempty"`      // songs the AI knows fit; used only when song_info has them
}

// planFields is the order Gemini fills the plan in: meaning first, song titles last. Every field is required, because
// Gemini leaves optional ones out.
var planFields = []string{"understood", "count", "my_songs", "new_to_me", "popular", "fame", "songs", "songs_like", "artists", "exclude_artists",
	"like_artists", "gender", "difficulty", "vocal", "country", "genres", "tags", "exclude_tags", "year_from", "year_to", "want_mr", "want_live", "titles"}

var planSchema = func() map[string]any {
	props := maps.Clone(querySchema["properties"].(map[string]any))
	props["understood"], props["fame"], props["my_songs"] = str(), str(), str()
	boolean := map[string]any{"type": "BOOLEAN"}
	props["count"], props["new_to_me"], props["songs_like"] = map[string]any{"type": "INTEGER"}, boolean, boolean
	ref := []string{"title", "artist"}
	refs := map[string]any{"type": "ARRAY", "items": map[string]any{"type": "OBJECT", "required": ref, "propertyOrdering": ref,
		"properties": map[string]any{"title": str(), "artist": str()}}}
	props["exclude_tags"], props["songs"], props["titles"] = strs(), refs, refs
	return map[string]any{"type": "OBJECT", "properties": props, "required": planFields, "propertyOrdering": planFields}
}()

// langName is the reply language by app language; "" is the Korean app.
var langName = map[string]string{"": "Korean", "en": "English", "vi": "Vietnamese", "th": "Thai", "id": "Indonesian",
	"zh": "Simplified Chinese", "zh-TW": "Traditional Chinese", "ja": "Japanese"}

func planPrompt(v Vocab, taste string) string {
	s := `You help someone at a Korean coin karaoke pick songs. First work out what they really want, then fill in the search plan. ` +
		`Write every field. Never add a condition they did not ask for: write "", 0, false or [] there.
understood: one short sentence, in the language of the request, saying what they want.
count: how many songs they ask for, 0 when they do not say.
my_songs: "keep" when the songs must come from their own saved list (내 보관함, 내 플리, 담아둔), "sung" when from songs they sang before, "similar" when they want other songs like their own, else empty.
new_to_me: true when they want songs they have not tried yet.
popular: true only when they want what is on the chart now (인기, 요즘 차트).
fame: "everyone" for songs everybody knows, famous songs, title tracks or sing-alongs; "hidden" for little-known gems; else empty.
titles: up to 15 real songs you are sure exist, with their singers, that fit the request. Fill it whenever the request needs knowledge about music ` +
		`(idols, generations, title tracks, a drama, an occasion, a purpose, a mood, songs like another song). Spread them over many singers. Leave it empty when my_songs is keep or sung.
songs: only songs the request itself names. songs_like: true when they want songs like it, false when they just typed the title. artists: singers whose own songs are wanted. exclude_artists: singers to leave out (X 말고, X 빼고). ` +
		`like_artists: singers named only for the vibe (X 같은, X 스타일); not also in artists.
gender: male, female or mixed, the singer's gender (girl group is female, boy group is male). difficulty: easy or hard. vocal: high or low, only when they speak about pitch.
year_from, year_to: 0 unless they name years or an era. want_mr, want_live: true only when they ask for MR or live versions.
country: one of ` + strings.Join(v.Countries, ", ") + `, only when they ask for pop, J-pop or one country's songs.
genres: from ` + strings.Join(v.Genres, ", ") + `.
tags: moods they want, from ` + strings.Join(Tags, ", ") + ` (finale: last song of the night, office: company dinner, ssum: flirting, classics: old favourites). exclude_tags: moods they do not want or that clash with the request, from the same list.
How to read common requests:
- 여자키로/남자키로 means singing in another key. Keep the original singer's gender as stated, put high in exclude_tags.
- 목풀기, 발성체크, 노래연습 means comfortable songs to warm up or practise with: difficulty easy, tags ballads, exclude_tags high, dance and hiphop, leave vocal empty.
- A song to sing for a boyfriend, girlfriend or a wedding is a love song: put breakup in exclude_tags. It is not a duet unless they say so.`
	if taste != "" {
		s += "\nAbout this person (use it only to choose among songs that fit; the request always wins):\n" + taste
	}
	return s
}

// PlanCached reads a question. path is "plan" or "cache". lang is the app language ("" is Korean); taste describes the
// member, "" when nothing may be shared. The cache key covers both, so nobody gets a plan made from someone else's taste.
func PlanCached(ctx context.Context, d Deps, v Vocab, text, lang, taste string) (Plan, string, error) {
	text = Normalize(text)
	sum := sha1.Sum([]byte(text + "\x00" + lang + "\x00" + taste))
	key := "airec:p4:" + hex.EncodeToString(sum[:])
	var p Plan
	if d.RDB != nil {
		if b, err := d.RDB.Get(ctx, key).Bytes(); err == nil && json.Unmarshal(b, &p) == nil {
			return p, "cache", nil
		}
	}
	if d.Gemini == nil {
		return Plan{}, "", errors.New("airec plan: no gemini")
	}
	gctx, cancel := context.WithTimeout(ctx, planTimeout)
	defer cancel()
	sys := planPrompt(v, taste)
	foreign := lang != "" && !hangul.MatchString(text)
	if foreign {
		sys += "\nThe request may be in " + langName[lang] + " or another language. Write song titles and singer names as written, or in their official Korean spelling."
	}
	raw, err := hedged(gctx, func(ctx context.Context) ([]byte, error) { return d.Gemini.GenerateJSON(ctx, sys, text, planSchema) })
	if err != nil {
		return Plan{}, "", err
	}
	if p, err = decodePlan(raw, v); err != nil {
		return Plan{}, "", err
	}
	addNegatedArtists(&p.Cond, text)
	if !foreign {
		checkAgainstText(&p.Cond, singerText(&p.Cond, text))
	}
	if d.DB != nil {
		resolveQueryArtists(ctx, d.DB, &p.Cond)
	}
	if b, err := json.Marshal(p); err == nil && d.RDB != nil {
		d.RDB.Set(ctx, key, b, 24*time.Hour) // cache errors are ignored
	}
	return p, "plan", nil
}

var (
	keyWord   = regexp.MustCompile(`(여|남)(?:자|성)?\s?키`)
	groupWord = map[string]string{"걸그룹": "female", "여돌": "female", "여가수": "female", "보이그룹": "male", "남돌": "male", "남가수": "male"}
)

// singerText returns text without "여자키", which is about the key and not the singer. Gemini's gender stays unless it is
// the key's own (then it may be that mistake); the rest of the sentence decides.
func singerText(q *Query, text string) string {
	m := keyWord.FindStringSubmatch(text)
	if m == nil {
		return text
	}
	if q.Gender == map[string]string{"여": "female", "남": "male"}[m[1]] {
		q.Gender = ""
	}
	text = keyWord.ReplaceAllString(text, " ")
	for w, g := range groupWord {
		if strings.Contains(text, w) {
			q.Gender = g
		}
	}
	return text
}

func decodePlan(raw []byte, v Vocab) (Plan, error) {
	q, err := decodeQuery(raw, v)
	if err != nil {
		return Plan{}, err
	}
	var r struct {
		Understood  string
		Count       int
		ExcludeTags []string `json:"exclude_tags"`
		Fame        string
		MySongs     string `json:"my_songs"`
		NewToMe     bool   `json:"new_to_me"`
		SongsLike   bool   `json:"songs_like"`
		Titles      []SongRef
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return Plan{}, err
	}
	p := Plan{Understood: strings.TrimSpace(r.Understood), Count: min(r.Count, maxCount), Cond: q, ExcludeTags: allowed(r.ExcludeTags, Tags),
		Fame: one(r.Fame, "everyone", "hidden"), Mine: one(r.MySongs, "keep", "sung", "similar"), New: r.NewToMe, Like: r.SongsLike}
	if p.Count < 1 {
		p.Count = maxCount
	}
	// Few songs have difficulty reviews, so the search goes by pitch: hard songs are high, easy ones are not.
	switch high := "high"; {
	case q.Difficulty == "hard" && !slices.Contains(p.ExcludeTags, high) && !slices.Contains(q.Tags, high):
		p.Cond.Tags = append(p.Cond.Tags, high)
	case q.Difficulty == "easy" && !slices.Contains(p.ExcludeTags, high) && !slices.Contains(q.Tags, high):
		p.ExcludeTags = append(p.ExcludeTags, high)
	}
	for _, t := range r.Titles {
		if t.Title != "" && t.Artist != "" && len(p.Titles) < maxTitles { // without a singer the wrong song would match
			p.Titles = append(p.Titles, t)
		}
	}
	return p, nil
}

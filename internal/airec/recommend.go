package airec

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"log"
	"math"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

type Deps struct {
	DB     *sql.DB
	RDB    *redis.Client
	Gemini *Gemini
	Vocab  func(context.Context) (Vocab, error) // caller caches this (1h)
	Rand   *rand.Rand
	Now    func() time.Time
}

type User struct {
	MemberID  int64
	Gender    string
	BirthYear int
	Foreign   bool // the app is shown in another language
}

func (u User) anonymous() bool {
	return u.Gender == "" || strings.EqualFold(u.Gender, "Unknown") || u.BirthYear == 0
}

type Result struct {
	Songs      []Scored
	Message    string
	Path       string
	Candidates int
	Plan       []byte // Ask only: JSON for llm_search_log.plan
}

// LoadPref returns answered=false when the member has no preference row.
func LoadPref(ctx context.Context, db *sql.DB, memberID int64) (Pref, bool, error) {
	var vr, sg sql.NullString
	var easy sql.NullBool
	var tags []byte // text[] as JSON: database/sql has no array scanner and pgx stdlib adds no dependency
	err := db.QueryRowContext(ctx, `select vocal_range, prefer_easy, to_json(tags), sing_gender from member_preference where member_id = $1`, memberID).Scan(&vr, &easy, &tags, &sg)
	if err == sql.ErrNoRows {
		return Pref{}, false, nil
	} else if err != nil {
		return Pref{}, false, err
	}
	p := Pref{VocalRange: vr.String, SingGender: sg.String}
	if len(tags) > 0 {
		if err := json.Unmarshal(tags, &p.Tags); err != nil {
			return Pref{}, false, err
		}
	}
	if easy.Valid {
		p.PreferEasy = &easy.Bool
	}
	return p, true, nil
}

// queryVector embeds text with a Redis cache; any failure returns nil (no semantic candidates), never an error.
func queryVector(ctx context.Context, d Deps, text string) []float32 {
	if d.Gemini == nil {
		return nil
	}
	sum := sha1.Sum([]byte(text))
	key := "airec:e:" + hex.EncodeToString(sum[:])
	if d.RDB != nil {
		var v []float32
		if b, err := d.RDB.Get(ctx, key).Bytes(); err == nil && json.Unmarshal(b, &v) == nil && len(v) == embedDim {
			return v
		}
	}
	ectx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	vs, err := d.Gemini.Embed(ectx, []string{text}, "RETRIEVAL_QUERY")
	if err != nil || len(vs) != 1 || len(vs[0]) != embedDim {
		if err != nil {
			log.Printf("airec embed failed: %v", err) // error text carries status/URL only, never the sentence
		} else {
			log.Printf("airec embed returned %d vectors of unexpected size", len(vs))
		}
		return nil
	}
	if b, err := json.Marshal(vs[0]); err == nil && d.RDB != nil {
		d.RDB.Set(ctx, key, b, 24*time.Hour)
	}
	return vs[0]
}

// Recommend never fails because of Gemini or Redis; only database errors are returned.
func Recommend(ctx context.Context, d Deps, u User, text string) (Result, error) {
	text = Normalize(text)
	var v Vocab
	if d.Vocab != nil {
		v, _ = d.Vocab(ctx) // empty vocab on error is fine
	}
	var (
		q    Query
		path string
		vec  []float32
		wg   sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		q, path = ParseCached(ctx, d.RDB, d.Gemini, d.DB, v, text, u.Foreign && !hangul.MatchString(text))
	}()
	go func() { defer wg.Done(); vec = queryVector(ctx, d, text) }()
	wg.Wait()
	return recommendQuery(ctx, d, u, q, path, vec)
}

// recommendQuery finds and ranks songs for conditions already read from the question.
func recommendQuery(ctx context.Context, d Deps, u User, q Query, path string, vec []float32) (Result, error) {
	p := pool{}
	if err := addLikeArtistCandidates(ctx, d.DB, p, &q); err != nil {
		return Result{}, err
	}
	if err := addConditionCandidates(ctx, d.DB, p, q); err != nil {
		return Result{}, err
	}
	if vec != nil {
		if err := addSemanticCandidates(ctx, d.DB, p, q, vec); err != nil {
			return Result{}, err
		}
	}
	seeds, err := addSeedCandidates(ctx, d.DB, p, q)
	if err != nil {
		return Result{}, err
	}
	scored, pref, err := scorePool(ctx, d, u, q, p)
	if err != nil {
		return Result{}, err
	}
	isSeed := func(s Scored) bool { return slices.Contains(seeds, DedupeKey(s.Title, s.Artist)) }
	pops, err := popCap(ctx, d.DB, u, q, slices.ContainsFunc(scored, func(s Scored) bool { return isSeed(s) && Foreign(s.Candidate) }))
	if err != nil {
		return Result{}, err
	}
	scored = slices.DeleteFunc(scored, func(s Scored) bool {
		return excluded(q, s.Artist) || isSeed(s) || remixTitle.MatchString(s.Title) && !slices.Contains(q.Artists, s.Artist)
	})
	var uncapped []string // "similar to <song>" queries keep the cap even when an artist is named
	if len(q.Songs) == 0 {
		uncapped = q.Artists
	}
	var songs, over []Scored // pop songs over the cap only fill in once everything else has run out
	for _, s := range Select(scored, len(scored), d.Rand, uncapped) {
		if Foreign(s.Candidate) && pops == 0 {
			over = append(over, s)
			continue
		} else if Foreign(s.Candidate) {
			pops--
		}
		songs = append(songs, s)
	}
	songs = append(songs, over...)
	res := Result{Songs: songs[:min(len(songs), 20)], Path: path, Candidates: len(scored)}
	switch {
	case len(res.Songs) == 0:
		res.Message = "검색 결과가 없습니다."
	case path == "fallback":
		res.Message = "간단 검색 결과예요"
	case q.Vocal == "" && pref.VocalRange == "high":
		res.Message = "고음 자신 있음 기준으로 골랐어요"
	case q.Vocal == "" && pref.VocalRange == "low":
		res.Message = "저음이 편한 기준으로 골랐어요"
	}
	return res, nil
}

// scorePool enriches the collected candidates and scores them against q and the member's preference.
func scorePool(ctx context.Context, d Deps, u User, q Query, p pool) ([]Scored, Pref, error) {
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	pv, err := personalVector(ctx, d.DB, u)
	if err != nil {
		return nil, Pref{}, err
	}
	if len(p) > 0 {
		if err := enrich(ctx, d.DB, p, q, u, now(), pv); err != nil {
			return nil, Pref{}, err
		}
	}
	var pref Pref
	if u.MemberID > 0 {
		if pref, _, err = LoadPref(ctx, d.DB, u.MemberID); err != nil {
			return nil, Pref{}, err
		}
	}
	pref.SingGender = pref.EffectiveSingGender(u.Gender) // ScoreAll boosts the gender the member sings
	cs := make([]Candidate, 0, len(p))
	for _, c := range p {
		cs = append(cs, *c)
	}
	return ScoreAll(q, pref, cs), pref, nil
}

// popCap is how many pop (ENG/JPN) songs a 20-song answer may hold: all when the question asks for pop (a country,
// a pop genre or tag, a foreign seed song or a named artist with foreign songs), else the member's own pop share (none for guests).
func popCap(ctx context.Context, db *sql.DB, u User, q Query, foreignSeed bool) (int, error) {
	asked := q.Country != "" || foreignSeed || slices.ContainsFunc(q.Genres, popGenre) ||
		slices.ContainsFunc(q.Tags, func(t string) bool { return t == "pop" || t == "jpop" })
	if names := append(slices.Clone(q.Artists), q.LikeArtists...); !asked && len(names) > 0 {
		if err := db.QueryRowContext(ctx, `select exists (select 1 from song_info where artist_name = any($1) and country in ('ENG','JPN') and deleted_at is null)`, names).Scan(&asked); err != nil {
			return 0, err
		}
	}
	if asked {
		return 20, nil
	}
	if u.MemberID == 0 {
		return 0, nil
	}
	share, err := popShare(ctx, db, u.MemberID)
	return int(math.Round(share * 20)), err
}

// PopMinSongs is how many kept or sung songs a member needs before their pop (ENG/JPN) share is trusted; fewer means no pop.
const PopMinSongs = 10

// popShare is the member's share of pop (ENG/JPN) songs among the songs they kept or sang; 0 under PopMinSongs songs.
func popShare(ctx context.Context, db *sql.DB, memberID int64) (float64, error) {
	var n, pop int
	err := db.QueryRowContext(ctx, `select count(*), count(*) filter (where s.country in ('ENG','JPN')) from song_info s where s.song_info_id in (
		select ks.song_info_id from keep_song ks join keep_list kl using (keep_list_id) where kl.member_id = $1 and ks.deleted_at is null and kl.deleted_at is null
		union select song_info_id from member_action where member_id = $1 and action_type = 'SING' and deleted_at is null)`, memberID).Scan(&n, &pop)
	if err != nil || n < PopMinSongs {
		return 0, err
	}
	return float64(pop) / float64(n), nil
}

// RecommendTags ranks each tag's songs separately and deals them out in turn so every chosen tag shows up; never calls Gemini.
// The member's sing gender (chosen, else account gender) filters every list. Pop (ENG/JPN) songs fill at most the member's
// own pop share of the 20 (none for guests and members with few records), except under the 팝송/J-POP tags.
func RecommendTags(ctx context.Context, d Deps, u User, tags []string) (Result, error) {
	var pref Pref
	var share float64
	if u.MemberID > 0 && len(tags) > 0 {
		var err error
		if pref, _, err = LoadPref(ctx, d.DB, u.MemberID); err != nil {
			return Result{}, err
		}
		if share, err = popShare(ctx, d.DB, u.MemberID); err != nil {
			return Result{}, err
		}
	}
	popCap := int(math.Round(share * 20))
	capped := func(tag string, s Scored) bool { return tag != "pop" && tag != "jpop" && Foreign(s.Candidate) }
	lists := make([][]Scored, len(tags))
	for i, tag := range tags {
		q := Query{Tags: []string{tag}, SingGender: pref.EffectiveSingGender(u.Gender)}
		p := pool{}
		if err := addConditionCandidates(ctx, d.DB, p, q); err != nil {
			return Result{}, err
		}
		scored, sp, err := scorePool(ctx, d, u, q, p)
		if err != nil {
			return Result{}, err
		}
		tagged := scored[:0] // the condition query also returns untagged filler; a tag's list holds only its own songs
		for _, s := range scored {
			if slices.Contains(s.Tags, tag) {
				s.Score += 0.3 * personal(q, sp, s.Candidate) // taste weighs 0.5 here: every song matches the tag equally
				tagged = append(tagged, s)
			}
		}
		// the top 20 within the pop cap, shuffled: varies each open but stays near the member's taste
		pop := 0
		for _, s := range Select(tagged, len(tagged), d.Rand, nil) { // rank all: skipped pop songs must not leave the list short
			if len(lists[i]) == 20 {
				break
			}
			if capped(tag, s) {
				if pop >= popCap {
					continue
				}
				pop++
			}
			lists[i] = append(lists[i], s)
		}
		if d.Rand != nil { // nil keeps score order for tests
			d.Rand.Shuffle(len(lists[i]), func(a, b int) { lists[i][a], lists[i][b] = lists[i][b], lists[i][a] })
		}
	}
	var out []Scored
	seen, perArtist, pops := map[string]bool{}, map[string]int{}, 0
	for left := true; left && len(out) < 20; {
		left = false
		for i, tag := range tags {
			for len(lists[i]) > 0 && len(out) < 20 {
				s := lists[i][0]
				lists[i] = lists[i][1:]
				k := DedupeKey(s.Title, s.Artist)
				if seen[k] || perArtist[s.Artist] >= 3 || capped(tag, s) && pops >= popCap {
					continue
				}
				if capped(tag, s) {
					pops++
				}
				seen[k] = true
				perArtist[s.Artist]++
				l := TagLabel[tag] // the app shows only Reasons[0], so the tag label always leads
				rs := slices.DeleteFunc(slices.Clone(s.Reasons), func(r string) bool { return r == l })
				s.Reasons = append([]string{l}, rs[:min(len(rs), 2)]...)
				out = append(out, s)
				left = true
				break
			}
		}
	}
	return Result{Songs: out}, nil
}

// excluded matches the whole name or one part of it, case-insensitively: "빅뱅" drops "빅뱅/BIGBANG" and "G-DRAGON, 빅뱅",
// but "V" does not drop "Davichi".
func excluded(q Query, artist string) bool {
	a := strings.ToLower(artist)
	parts := strings.FieldsFunc(a, func(r rune) bool { return strings.ContainsRune("/,&()[]+", r) })
	return slices.ContainsFunc(q.ExcludeArtists, func(x string) bool {
		x = strings.ToLower(strings.TrimSpace(x))
		return x != "" && (a == x || slices.ContainsFunc(parts, func(p string) bool { return strings.TrimSpace(p) == x }))
	})
}

package airec

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"log"
	"math/rand"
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
}

func (u User) anonymous() bool {
	return u.Gender == "" || strings.EqualFold(u.Gender, "Unknown") || u.BirthYear == 0
}

type Result struct {
	Songs      []Scored
	Message    string
	Path       string
	Candidates int
}

// LoadPref returns answered=false when the member has no preference row.
func LoadPref(ctx context.Context, db *sql.DB, memberID int64) (Pref, bool, error) {
	var vr sql.NullString
	var easy sql.NullBool
	var tags []byte // text[] as JSON: database/sql has no array scanner and pgx stdlib adds no dependency
	err := db.QueryRowContext(ctx, `select vocal_range, prefer_easy, to_json(tags) from member_preference where member_id = $1`, memberID).Scan(&vr, &easy, &tags)
	if err == sql.ErrNoRows {
		return Pref{}, false, nil
	} else if err != nil {
		return Pref{}, false, err
	}
	p := Pref{VocalRange: vr.String}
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
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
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
	go func() { defer wg.Done(); q, path = ParseCached(ctx, d.RDB, d.Gemini, d.DB, v, text) }()
	go func() { defer wg.Done(); vec = queryVector(ctx, d, text) }()
	wg.Wait()

	p := pool{}
	if err := addConditionCandidates(ctx, d.DB, p, q); err != nil {
		return Result{}, err
	}
	if vec != nil {
		if err := addSemanticCandidates(ctx, d.DB, p, q, vec); err != nil {
			return Result{}, err
		}
	}
	if err := addSeedCandidates(ctx, d.DB, p, q); err != nil {
		return Result{}, err
	}
	pv, err := personalVector(ctx, d.DB, u)
	if err != nil {
		return Result{}, err
	}
	if len(p) > 0 {
		if err := enrich(ctx, d.DB, p, q, u, now(), pv); err != nil {
			return Result{}, err
		}
	}

	var pref Pref
	if u.MemberID > 0 {
		if pref, _, err = LoadPref(ctx, d.DB, u.MemberID); err != nil {
			return Result{}, err
		}
	}
	cs := make([]Candidate, 0, len(p))
	for _, c := range p {
		cs = append(cs, *c)
	}
	var uncapped []string // "similar to <song>" queries keep the cap even when an artist is named
	if len(q.Songs) == 0 {
		uncapped = q.Artists
	}
	res := Result{Songs: Select(ScoreAll(q, pref, cs), 20, d.Rand, uncapped), Path: path, Candidates: len(cs)}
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

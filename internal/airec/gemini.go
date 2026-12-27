// Package airec holds the AI recommendation pieces (Gemini client, ranking).
package airec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	embedDim   = 768
	embedBatch = 100
)

var (
	ErrRateLimited = errors.New("gemini rate limited")
	errOverloaded  = errors.New("status 503")
)

type Gemini struct {
	Key, BaseURL, Model, EmbedModel string // Key may hold several comma-separated keys, used round-robin
	HTTP                            *http.Client
	n                               atomic.Uint32
}

// apiKey returns the next key round-robin when Key holds several comma-separated ones (spreads free-tier quota).
func (g *Gemini) apiKey() string {
	if !strings.Contains(g.Key, ",") {
		return g.Key
	}
	var keys []string
	for _, k := range strings.Split(g.Key, ",") {
		if k = strings.TrimSpace(k); k != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return g.Key
	}
	return keys[(g.n.Add(1)-1)%uint32(len(keys))]
}

// NewGeminiFromEnv returns nil when GEMINI_API_KEY is empty.
func NewGeminiFromEnv() *Gemini {
	key := os.Getenv("GEMINI_API_KEY")
	if key == "" {
		return nil
	}
	def := func(k, d string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return d
	}
	return &Gemini{
		Key:        key,
		BaseURL:    strings.TrimRight(def("GEMINI_BASE_URL", "https://generativelanguage.googleapis.com"), "/"),
		Model:      def("GEMINI_MODEL", "gemini-2.5-flash-lite"),
		EmbedModel: def("GEMINI_EMBED_MODEL", "gemini-embedding-001"),
		HTTP:       &http.Client{Timeout: 10 * time.Second},
	}
}

// call POSTs body to models/{model}:{method} and decodes the JSON reply into out.
func (g *Gemini) call(ctx context.Context, model, method string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.BaseURL+"/v1beta/models/"+model+":"+method, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", g.apiKey())
	resp, err := g.HTTP.Do(req)
	if err != nil {
		// url.Error carries only the URL (no key, which is in a header).
		return fmt.Errorf("gemini %s: %w", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return ErrRateLimited
	}
	if resp.StatusCode == http.StatusServiceUnavailable {
		return fmt.Errorf("gemini %s: %w", method, errOverloaded)
	}
	if resp.StatusCode/100 != 2 {
		io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("gemini %s: status %d", method, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (g *Gemini) GenerateJSON(ctx context.Context, system, user string, schema map[string]any) ([]byte, error) {
	body := map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": system}}},
		"contents":          []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": user}}}},
		"generationConfig":  map[string]any{"responseMimeType": "application/json", "responseSchema": schema},
	}
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	err := g.call(ctx, g.Model, "generateContent", body, &out)
	if errors.Is(err, errOverloaded) { // short-lived and common (5 of 28 calls on 2026-12-26); ctx still bounds the total time
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
			err = g.call(ctx, g.Model, "generateContent", body, &out)
		}
	}
	if err != nil {
		return nil, err
	}
	if len(out.Candidates) == 0 || len(out.Candidates[0].Content.Parts) == 0 || out.Candidates[0].Content.Parts[0].Text == "" {
		return nil, errors.New("gemini generateContent: empty response")
	}
	return []byte(out.Candidates[0].Content.Parts[0].Text), nil
}

var hedgeAfter = 2 * time.Second

// hedged asks a second time when no answer came within hedgeAfter and takes the first good answer: on the free tier the
// same call takes 1 to over 4 seconds (13 of 28 questions timed out on 2026-12-26). An error before that is returned as is.
func hedged(ctx context.Context, ask func(context.Context) ([]byte, error)) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type reply struct {
		b   []byte
		err error
	}
	got := make(chan reply, 2)
	run := func() {
		b, err := ask(ctx)
		got <- reply{b, err}
	}
	go run()
	again := time.After(hedgeAfter)
	for waiting := 1; ; {
		select {
		case <-again:
			waiting++
			go run()
		case r := <-got:
			if waiting--; r.err == nil || waiting == 0 {
				return r.b, r.err
			}
		}
	}
}

type embedValues struct {
	Values []float32 `json:"values"`
}

// Embed returns unit-length 768-dim vectors (truncated vectors are not normalized by the API).
func (g *Gemini) Embed(ctx context.Context, texts []string, task string) ([][]float32, error) {
	var res [][]float32
	for i := 0; i < len(texts); i += embedBatch {
		chunk := texts[i:min(i+embedBatch, len(texts))]
		vs, err := g.embedChunk(ctx, chunk, task)
		if err != nil {
			return nil, err
		}
		res = append(res, vs...)
	}
	return res, nil
}

func (g *Gemini) embedChunk(ctx context.Context, texts []string, task string) ([][]float32, error) {
	item := func(t string) map[string]any {
		return map[string]any{
			"model":                "models/" + g.EmbedModel,
			"content":              map[string]any{"parts": []any{map[string]any{"text": t}}},
			"taskType":             task,
			"outputDimensionality": embedDim,
		}
	}
	var vs []embedValues
	if len(texts) == 1 {
		var out struct {
			Embedding embedValues `json:"embedding"`
		}
		if err := g.call(ctx, g.EmbedModel, "embedContent", item(texts[0]), &out); err != nil {
			return nil, err
		}
		vs = []embedValues{out.Embedding}
	} else {
		reqs := make([]any, len(texts))
		for i, t := range texts {
			reqs[i] = item(t)
		}
		var out struct {
			Embeddings []embedValues `json:"embeddings"`
		}
		if err := g.call(ctx, g.EmbedModel, "batchEmbedContents", map[string]any{"requests": reqs}, &out); err != nil {
			return nil, err
		}
		vs = out.Embeddings
	}
	if len(vs) != len(texts) {
		return nil, fmt.Errorf("gemini embed: got %d vectors for %d texts", len(vs), len(texts))
	}
	res := make([][]float32, len(vs))
	for i, v := range vs {
		var n float64
		for _, x := range v.Values {
			n += float64(x) * float64(x)
		}
		if n == 0 {
			return nil, errors.New("gemini embed: empty vector")
		}
		n = math.Sqrt(n)
		for j := range v.Values {
			v.Values[j] = float32(float64(v.Values[j]) / n)
		}
		res[i] = v.Values
	}
	return res, nil
}

// VectorLiteral formats v as a pgvector literal like "[0.1,0.2]".
func VectorLiteral(v []float32) string {
	var sb strings.Builder
	sb.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	sb.WriteByte(']')
	return sb.String()
}

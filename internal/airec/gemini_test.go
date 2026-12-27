package airec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestGemini(h http.HandlerFunc) (*Gemini, *httptest.Server) {
	srv := httptest.NewServer(h)
	return &Gemini{Key: "k-123", BaseURL: srv.URL, Model: "m", EmbedModel: "e", HTTP: srv.Client()}, srv
}

func TestGenerateJSONSendsSchemaAndKeyHeader(t *testing.T) {
	var body map[string]any
	var gotKey, gotQuery, gotPath string
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		gotKey, gotQuery, gotPath = r.Header.Get("x-goog-api-key"), r.URL.RawQuery, r.URL.Path
		json.NewDecoder(r.Body).Decode(&body)
		fmt.Fprint(w, `{"candidates":[{"content":{"parts":[{"text":"{\"a\":1}"}]}}]}`)
	})
	defer srv.Close()
	out, err := g.GenerateJSON(context.Background(), "sys", "usr", map[string]any{"type": "OBJECT"})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"a":1}` {
		t.Fatalf("out=%s", out)
	}
	if gotKey != "k-123" || strings.Contains(gotQuery, "k-123") || gotQuery != "" {
		t.Fatalf("key=%q query=%q", gotKey, gotQuery)
	}
	if gotPath != "/v1beta/models/m:generateContent" {
		t.Fatalf("path=%s", gotPath)
	}
	gc := body["generationConfig"].(map[string]any)
	if gc["responseSchema"] == nil || gc["responseMimeType"] != "application/json" {
		t.Fatalf("generationConfig=%v", gc)
	}
}

func TestAPIKeyRoundRobin(t *testing.T) {
	var keys []string
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("x-goog-api-key"))
		fmt.Fprint(w, `{"candidates":[{"content":{"parts":[{"text":"{}"}]}}]}`)
	})
	defer srv.Close()
	g.Key = "a, b ,c" // spaces and order must be trimmed and cycled
	for i := 0; i < 4; i++ {
		if _, err := g.GenerateJSON(context.Background(), "s", "u", nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(keys, ","); got != "a,b,c,a" {
		t.Fatalf("keys=%q want a,b,c,a", got)
	}
}

func TestGenerateJSONEmptyCandidatesIsError(t *testing.T) {
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"candidates":[]}`) })
	defer srv.Close()
	if _, err := g.GenerateJSON(context.Background(), "s", "u", nil); err == nil {
		t.Fatal("want error")
	}
}

func TestGenerateJSON429IsRateLimited(t *testing.T) {
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) })
	defer srv.Close()
	_, err := g.GenerateJSON(context.Background(), "s", "u", nil)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("err=%v", err)
	}
}

func TestGenerateJSON500HasStatusNotKey(t *testing.T) {
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) })
	defer srv.Close()
	_, err := g.GenerateJSON(context.Background(), "s", "u", nil)
	if err == nil || !strings.Contains(err.Error(), "500") || strings.Contains(err.Error(), "k-123") {
		t.Fatalf("err=%v", err)
	}
}

func TestGenerateJSONRespectsContext(t *testing.T) {
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { time.Sleep(300 * time.Millisecond) })
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := g.GenerateJSON(ctx, "s", "u", nil)
	if err == nil || time.Since(start) > 250*time.Millisecond {
		t.Fatalf("err=%v elapsed=%v", err, time.Since(start))
	}
}

func vec(n int) string {
	v := make([]string, n)
	for i := range v {
		v[i] = "3"
	}
	return "[" + strings.Join(v, ",") + "]"
}

func TestEmbedBatchNormalizes(t *testing.T) {
	var body map[string]any
	var gotPath string
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		json.NewDecoder(r.Body).Decode(&body)
		fmt.Fprintf(w, `{"embeddings":[{"values":%s},{"values":%s}]}`, vec(768), vec(768))
	})
	defer srv.Close()
	out, err := g.Embed(context.Background(), []string{"a", "b"}, "RETRIEVAL_DOCUMENT")
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || len(out[0]) != 768 || len(out[1]) != 768 {
		t.Fatalf("shape %d", len(out))
	}
	var n float64
	for _, x := range out[0] {
		n += float64(x) * float64(x)
	}
	if math.Abs(math.Sqrt(n)-1) > 1e-4 {
		t.Fatalf("norm=%v", math.Sqrt(n))
	}
	if gotPath != "/v1beta/models/e:batchEmbedContents" {
		t.Fatalf("path=%s", gotPath)
	}
	req := body["requests"].([]any)[0].(map[string]any)
	if req["outputDimensionality"] != float64(768) || req["taskType"] != "RETRIEVAL_DOCUMENT" || req["model"] != "models/e" {
		t.Fatalf("req=%v", req)
	}
}

func TestEmbedSingleUsesEmbedContent(t *testing.T) {
	var gotPath string
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		fmt.Fprintf(w, `{"embedding":{"values":%s}}`, vec(768))
	})
	defer srv.Close()
	out, err := g.Embed(context.Background(), []string{"a"}, "RETRIEVAL_QUERY")
	if err != nil || len(out) != 1 || gotPath != "/v1beta/models/e:embedContent" {
		t.Fatalf("err=%v path=%s", err, gotPath)
	}
}

func TestEmbedSplitsOver100(t *testing.T) {
	calls := 0
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var b struct{ Requests []any }
		json.NewDecoder(r.Body).Decode(&b)
		vs := make([]string, len(b.Requests))
		for i := range vs {
			vs[i] = `{"values":[1,0]}`
		}
		fmt.Fprintf(w, `{"embeddings":[%s]}`, strings.Join(vs, ","))
	})
	defer srv.Close()
	out, err := g.Embed(context.Background(), make([]string, 250), "RETRIEVAL_DOCUMENT")
	if err != nil || len(out) != 250 || calls != 3 {
		t.Fatalf("err=%v len=%d calls=%d", err, len(out), calls)
	}
}

func TestEmbedCountMismatchIsError(t *testing.T) {
	g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"embeddings":[{"values":[1]}]}`) })
	defer srv.Close()
	if _, err := g.Embed(context.Background(), []string{"a", "b"}, "RETRIEVAL_QUERY"); err == nil {
		t.Fatal("want error")
	}
}

func TestNewGeminiFromEnvNilWithoutKey(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	if NewGeminiFromEnv() != nil {
		t.Fatal("want nil")
	}
	t.Setenv("GEMINI_API_KEY", "x")
	g := NewGeminiFromEnv()
	if g == nil || g.Model != "gemini-2.5-flash-lite" || g.EmbedModel != "gemini-embedding-001" || g.BaseURL != "https://generativelanguage.googleapis.com" {
		t.Fatalf("%+v", g)
	}
}

func TestVectorLiteral(t *testing.T) {
	if got := VectorLiteral([]float32{0.5, -1}); got != "[0.5,-1]" {
		t.Fatal(got)
	}
}

func TestGenerateJSONTriesOnceMoreWhenOverloaded(t *testing.T) {
	for _, c := range []struct {
		name  string
		codes []int
		calls int
		ok    bool
	}{{"once", []int{503, 200}, 2, true}, {"twice", []int{503, 503, 200}, 2, false}, {"other error", []int{500, 200}, 1, false}, {"rate limit", []int{429, 200}, 1, false}} {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			g, srv := newTestGemini(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(b), "usr") {
					t.Errorf("call %d has no body", calls)
				}
				w.WriteHeader(c.codes[calls])
				calls++
				fmt.Fprint(w, `{"candidates":[{"content":{"parts":[{"text":"{}"}]}}]}`)
			})
			defer srv.Close()
			_, err := g.GenerateJSON(context.Background(), "sys", "usr", nil)
			if (err == nil) != c.ok || calls != c.calls {
				t.Errorf("calls=%d err=%v", calls, err)
			}
		})
	}
}

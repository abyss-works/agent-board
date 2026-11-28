package embed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/store/pg"
)

const (
	testRouterSecret = "or-dummy-secret-token-0123456789"
	testPrimarySec   = "pa-dummy-primary-token-0123456789"
)

// fakeProvider serves Voyage-style and OpenRouter-style embeddings and rerank
// responses, with the status controlled per test.
type fakeProvider struct {
	voyageStyle bool
	status      atomic.Int32
	delay       atomic.Int64
	calls       atomic.Int32
	mu          sync.Mutex
	last        map[string]any
}

func (f *fakeProvider) handler(vectorDim int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if d := f.delay.Load(); d > 0 {
			select {
			case <-time.After(time.Duration(d)):
			case <-r.Context().Done():
				return
			}
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.last = body
		f.mu.Unlock()
		if st := int(f.status.Load()); st != 0 && st != 200 {
			w.WriteHeader(st)
			_, _ = w.Write([]byte(`{"error":{"message":"denied for key ` + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") + `"}}`))
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/embeddings"):
			inputs, _ := body["input"].([]any)
			data := make([]map[string]any, len(inputs))
			for i := range inputs {
				data[i] = map[string]any{"index": i, "embedding": makeVector(vectorDim, 0.1)}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "usage": map[string]any{"prompt_tokens": 3, "total_tokens": 3}})
		case strings.HasSuffix(r.URL.Path, "/rerank"):
			docs, _ := body["documents"].([]any)
			res := make([]map[string]any, len(docs))
			for i := range docs {
				res[i] = map[string]any{"index": i, "relevance_score": 0.9 - float64(i)*0.1}
			}
			key := "results"
			if f.voyageStyle {
				key = "data"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{key: res})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func newFakeEmbedPair(t *testing.T, primary, secondary *fakeProvider, state *FallbackState) (*FallbackEmbedder, *FallbackReranker) {
	t.Helper()
	primary.voyageStyle = true
	ps := httptest.NewServer(primary.handler(1024))
	ss := httptest.NewServer(secondary.handler(1024))
	t.Cleanup(ps.Close)
	t.Cleanup(ss.Close)
	ve := NewVoyageEmbedder(VoyageEmbedderConfig{BaseURL: ps.URL, APIKey: testPrimarySec})
	vr := NewVoyageReranker(VoyageRerankerConfig{BaseURL: ps.URL, APIKey: testPrimarySec})
	oe := NewOpenRouterEmbedder(OpenRouterEmbedderConfig{BaseURL: ss.URL, APIKey: testRouterSecret})
	or := NewOpenRouterReranker(OpenRouterRerankerConfig{BaseURL: ss.URL, APIKey: testRouterSecret})
	e, err := NewFallbackEmbedder(ve, oe, state)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewFallbackReranker(vr, or, state)
	if err != nil {
		t.Fatal(err)
	}
	return e, r
}

func TestOpenRouterAdapters(t *testing.T) {
	var fp fakeProvider
	srv := httptest.NewServer(fp.handler(1024))
	defer srv.Close()
	e := NewOpenRouterEmbedder(OpenRouterEmbedderConfig{BaseURL: srv.URL, APIKey: " " + testRouterSecret + " "})
	if e.Model() != "mongodb/voyage-4" || e.Dimensions() != 1024 || e.Provider() != "openrouter" {
		t.Fatalf("identity: %s %d %s", e.Model(), e.Dimensions(), e.Provider())
	}
	vec, u, err := e.EmbedQuery(context.Background(), "hello")
	if err != nil || len(vec) != 1024 || u.PromptTokens != 3 {
		t.Fatalf("EmbedQuery: len=%d usage=%+v err=%v", len(vec), u, err)
	}
	fp.mu.Lock()
	if fp.last["model"] != "mongodb/voyage-4" || fp.last["dimensions"] != float64(1024) || fp.last["input_type"] != "query" {
		t.Fatalf("request body: %+v", fp.last)
	}
	fp.mu.Unlock()
	if _, _, err := e.EmbedDocuments(context.Background(), []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}

	r := NewOpenRouterReranker(OpenRouterRerankerConfig{BaseURL: srv.URL, APIKey: testRouterSecret})
	res, _, err := r.Rerank(context.Background(), "q", []pg.RerankDocument{{ID: "a", Text: "x"}, {ID: "b", Text: "y"}}, 1)
	if err != nil || len(res) != 1 || res[0].ID != "a" {
		t.Fatalf("Rerank: %+v %v", res, err)
	}
	if fp.last["model"] != "mongodb/rerank-3-lite" {
		t.Fatalf("rerank model: %v", fp.last["model"])
	}
}

func TestOpenRouterErrorsAreSanitized(t *testing.T) {
	var fp fakeProvider
	fp.status.Store(402)
	srv := httptest.NewServer(fp.handler(1024))
	defer srv.Close()
	e := NewOpenRouterEmbedder(OpenRouterEmbedderConfig{BaseURL: srv.URL, APIKey: testRouterSecret})
	_, _, err := e.EmbedQuery(context.Background(), "q")
	if err == nil || strings.Contains(err.Error(), testRouterSecret) {
		t.Fatalf("error must exist and not echo the key: %v", err)
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.StatusCode != 402 || ae.Provider != "openrouter" {
		t.Fatalf("classification: %+v", ae)
	}

	bad := NewOpenRouterEmbedder(OpenRouterEmbedderConfig{BaseURL: srv.URL, APIKey: "bad\nkey"})
	if _, _, err := bad.EmbedQuery(context.Background(), "q"); !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "bad\nkey") {
		t.Fatalf("control characters: %v", err)
	}
	missing := NewOpenRouterReranker(OpenRouterRerankerConfig{BaseURL: srv.URL})
	if _, _, err := missing.Rerank(context.Background(), "q", []pg.RerankDocument{{Text: "x"}}, 1); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("missing key: %v", err)
	}
}

func TestOpenRouterBlocksRedirectsAndBadDimensions(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer target.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redir.Close()
	e := NewOpenRouterEmbedder(OpenRouterEmbedderConfig{BaseURL: redir.URL, APIKey: testRouterSecret})
	if _, _, err := e.EmbedQuery(context.Background(), "q"); err == nil {
		t.Fatal("redirect must fail")
	}
	if hits.Load() != 0 {
		t.Fatal("redirect was followed")
	}

	var fp fakeProvider
	short := httptest.NewServer(fp.handler(8))
	defer short.Close()
	e = NewOpenRouterEmbedder(OpenRouterEmbedderConfig{BaseURL: short.URL, APIKey: testRouterSecret})
	if _, _, err := e.EmbedQuery(context.Background(), "q"); !errors.Is(err, ErrDimensionMismatch) {
		t.Fatalf("want dimension mismatch, got %v", err)
	}
}

func TestFallbackOnCredentialAndBalanceErrors(t *testing.T) {
	for _, status := range []int{401, 402, 403} {
		var p, s fakeProvider
		p.status.Store(int32(status))
		now := time.Unix(1000, 0)
		var events []FallbackEvent
		st := NewFallbackState(FallbackConfig{Now: func() time.Time { return now }, OnFallback: func(ev FallbackEvent) { events = append(events, ev) }})
		e, _ := newFakeEmbedPair(t, &p, &s, st)

		_, u, err := e.EmbedQuery(context.Background(), "q")
		if err != nil || u.Provider != "openrouter" {
			t.Fatalf("status %d: provider=%q err=%v", status, u.Provider, err)
		}
		if p.calls.Load() != 1 || len(events) != 1 {
			t.Fatalf("status %d: primary calls=%d events=%d", status, p.calls.Load(), len(events))
		}
		// Circuit open: primary is skipped for the auth cooldown.
		for i := 0; i < 3; i++ {
			if _, _, err := e.EmbedQuery(context.Background(), "q"); err != nil {
				t.Fatal(err)
			}
		}
		if p.calls.Load() != 1 {
			t.Fatalf("status %d: primary called during cooldown: %d", status, p.calls.Load())
		}
		// Soft cooldown length is not enough; the long one still holds.
		now = now.Add(DefaultFallbackSoftCooldown + time.Second)
		_, _, _ = e.EmbedQuery(context.Background(), "q")
		if p.calls.Load() != 1 {
			t.Fatalf("status %d: auth cooldown ended too early", status)
		}
		// After the auth cooldown the primary is probed again and recovers.
		now = now.Add(DefaultFallbackAuthCooldown)
		p.status.Store(0)
		_, u, err = e.EmbedQuery(context.Background(), "q")
		if err != nil || u.Provider != "voyage" || p.calls.Load() != 2 {
			t.Fatalf("status %d: recovery provider=%q calls=%d err=%v", status, u.Provider, p.calls.Load(), err)
		}
	}
}

func TestFallbackOnTransientErrorsUsesShortCooldown(t *testing.T) {
	for _, status := range []int{429, 500, 503} {
		var p, s fakeProvider
		p.status.Store(int32(status))
		now := time.Unix(1000, 0)
		st := NewFallbackState(FallbackConfig{Now: func() time.Time { return now }})
		_, r := newFakeEmbedPair(t, &p, &s, st)
		docs := []pg.RerankDocument{{ID: "a", Text: "x"}, {ID: "b", Text: "y"}}
		_, u, err := r.Rerank(context.Background(), "q", docs, 2)
		if err != nil || u.Provider != "openrouter" {
			t.Fatalf("status %d: %q %v", status, u.Provider, err)
		}
		now = now.Add(DefaultFallbackSoftCooldown + time.Second)
		p.status.Store(0)
		_, u, err = r.Rerank(context.Background(), "q", docs, 2)
		if err != nil || u.Provider != "voyage" {
			t.Fatalf("status %d after cooldown: %q %v", status, u.Provider, err)
		}
	}
}

func TestFallbackOnTimeoutAndTransportError(t *testing.T) {
	var p, s fakeProvider
	p.delay.Store(int64(2 * time.Second))
	st := NewFallbackState(FallbackConfig{QueryTimeout: 50 * time.Millisecond})
	e, _ := newFakeEmbedPair(t, &p, &s, st)
	start := time.Now()
	_, u, err := e.EmbedQuery(context.Background(), "q")
	if err != nil || u.Provider != "openrouter" {
		t.Fatalf("timeout fallback: %q %v", u.Provider, err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("fallback was not bounded by the query cap: %v", time.Since(start))
	}

	// Primary unreachable.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	ss := httptest.NewServer(s.handler(1024))
	defer ss.Close()
	ve := NewVoyageEmbedder(VoyageEmbedderConfig{BaseURL: deadURL, APIKey: testPrimarySec})
	oe := NewOpenRouterEmbedder(OpenRouterEmbedderConfig{BaseURL: ss.URL, APIKey: testRouterSecret})
	fe, err := NewFallbackEmbedder(ve, oe, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, u, err := fe.EmbedQuery(context.Background(), "q"); err != nil || u.Provider != "openrouter" {
		t.Fatalf("transport fallback: %q %v", u.Provider, err)
	}
}

func TestIndexPathUsesLongerCap(t *testing.T) {
	var p, s fakeProvider
	p.delay.Store(int64(200 * time.Millisecond))
	st := NewFallbackState(FallbackConfig{QueryTimeout: 50 * time.Millisecond, IndexTimeout: 5 * time.Second})
	e, _ := newFakeEmbedPair(t, &p, &s, st)
	_, u, err := e.EmbedDocuments(context.Background(), []string{"a"})
	if err != nil || u.Provider != "voyage" {
		t.Fatalf("index path should wait for the primary: %q %v", u.Provider, err)
	}
}

func TestOnlyOpenRouterKeyWorks(t *testing.T) {
	var s fakeProvider
	ss := httptest.NewServer(s.handler(1024))
	defer ss.Close()
	p, err := NewProviders(ProviderConfig{OpenRouterAPIKey: testRouterSecret, OpenRouterBaseURL: ss.URL})
	if err != nil || p == nil {
		t.Fatalf("providers: %v %v", p, err)
	}
	if p.Embedder.Provider() != "voyage" || p.Embedder.Model() != "voyage-4" || p.Embedder.Dimensions() != 1024 {
		t.Fatalf("identity must match the direct adapter: %s %s %d", p.Embedder.Provider(), p.Embedder.Model(), p.Embedder.Dimensions())
	}
	_, u, err := p.Embedder.EmbedQuery(context.Background(), "q")
	if err != nil || u.Provider != "openrouter" {
		t.Fatalf("openrouter only: %q %v", u.Provider, err)
	}
	if _, u, err := p.Reranker.Rerank(context.Background(), "q", []pg.RerankDocument{{ID: "a", Text: "x"}}, 1); err != nil || u.Provider != "openrouter" {
		t.Fatalf("rerank openrouter only: %q %v", u.Provider, err)
	}
}

func TestNoKeysMeansNoProviders(t *testing.T) {
	p, err := NewProviders(ProviderConfig{})
	if p != nil || err != nil {
		t.Fatalf("want nil,nil got %v %v", p, err)
	}
}

func TestOnlyVoyageKeyHasNoQueryCap(t *testing.T) {
	var pf fakeProvider
	pf.voyageStyle = true
	pf.delay.Store(int64(150 * time.Millisecond))
	ps := httptest.NewServer(pf.handler(1024))
	defer ps.Close()
	p, err := NewProviders(ProviderConfig{VoyageAPIKey: testPrimarySec, VoyageBaseURL: ps.URL, QueryTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if _, u, err := p.Embedder.EmbedQuery(context.Background(), "q"); err != nil || u.Provider != "voyage" {
		t.Fatalf("voyage only must not be capped: %q %v", u.Provider, err)
	}
}

func TestBothProvidersFailReturnsError(t *testing.T) {
	var p, s fakeProvider
	p.status.Store(500)
	s.status.Store(500)
	e, r := newFakeEmbedPair(t, &p, &s, nil)
	_, _, err := e.EmbedQuery(context.Background(), "q")
	if err == nil || strings.Contains(err.Error(), testRouterSecret) || strings.Contains(err.Error(), testPrimarySec) {
		t.Fatalf("want sanitized error, got %v", err)
	}
	if _, _, err := r.Rerank(context.Background(), "q", []pg.RerankDocument{{ID: "a", Text: "x"}}, 1); err == nil {
		t.Fatal("rerank must fail when both providers fail")
	}
}

func TestClientErrorsDoNotFallBack(t *testing.T) {
	var p, s fakeProvider
	p.status.Store(422)
	e, _ := newFakeEmbedPair(t, &p, &s, nil)
	if _, _, err := e.EmbedQuery(context.Background(), "q"); err == nil {
		t.Fatal("422 must surface")
	}
	if s.calls.Load() != 0 {
		t.Fatal("422 must not reach the secondary")
	}
}

func TestCancelledCallerDoesNotFallBack(t *testing.T) {
	var p, s fakeProvider
	p.delay.Store(int64(time.Second))
	e, _ := newFakeEmbedPair(t, &p, &s, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	if _, _, err := e.EmbedQuery(ctx, "q"); err == nil {
		t.Fatal("cancelled call must fail")
	}
	if s.calls.Load() != 0 {
		t.Fatal("cancellation must not trigger fallback")
	}
}

func TestMismatchedModelsOrDimensionsAreRejected(t *testing.T) {
	ve := NewVoyageEmbedder(VoyageEmbedderConfig{APIKey: testPrimarySec})
	if _, err := NewFallbackEmbedder(ve, NewOpenRouterEmbedder(OpenRouterEmbedderConfig{APIKey: testRouterSecret, Model: "other/voyage-3"}), nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("model mismatch: %v", err)
	}
	if _, err := NewFallbackEmbedder(ve, NewOpenRouterEmbedder(OpenRouterEmbedderConfig{APIKey: testRouterSecret, Dimensions: 512}), nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("dimension mismatch: %v", err)
	}
	vr := NewVoyageReranker(VoyageRerankerConfig{APIKey: testPrimarySec})
	if _, err := NewFallbackReranker(vr, NewOpenRouterReranker(OpenRouterRerankerConfig{APIKey: testRouterSecret, Model: "mongodb/rerank-2"}), nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("rerank model mismatch: %v", err)
	}
	_, err := NewProviders(ProviderConfig{VoyageAPIKey: testPrimarySec, OpenRouterAPIKey: testRouterSecret, OpenRouterEmbedModel: "mongodb/voyage-3"})
	if err == nil || strings.Contains(err.Error(), testRouterSecret) || strings.Contains(err.Error(), testPrimarySec) {
		t.Fatalf("NewProviders mismatch must fail without secrets: %v", err)
	}
	if _, err := NewFallbackEmbedder(nil, nil, nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("no providers: %v", err)
	}
}

func TestFallbackStatsCount(t *testing.T) {
	var p, s fakeProvider
	p.status.Store(503)
	st := NewFallbackState(FallbackConfig{})
	e, _ := newFakeEmbedPair(t, &p, &s, st)
	for i := 0; i < 3; i++ {
		if _, _, err := e.EmbedQuery(context.Background(), "q"); err != nil {
			t.Fatal(err)
		}
	}
	got := st.Stats()
	if got.Fallbacks != 1 || got.SecondaryCalls != 3 || got.Skipped != 2 || got.PrimaryCalls != 0 {
		t.Fatalf("stats: %+v", got)
	}
}

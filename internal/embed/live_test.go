//go:build live

package embed

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/store/pg"
)

// Live checks call the real provider APIs. They run only with the live build
// tag and read keys from AGB_LIVE_OPENROUTER_API_KEY and AGB_LIVE_VOYAGE_API_KEY;
// a test is skipped when its key is empty. Nothing here prints a key.

var liveQueries = []string{
	"how do I rotate an access credential", "password storage rules", "release branch merge policy",
	"database backup restore procedure", "korean tokenizer particle handling", "why was the vector dimension fixed",
	"rerank cutoff threshold meaning", "how are failed index jobs retried", "who can close an issue",
	"milestone status transitions", "label rename behavior", "document supersede relation",
	"graph edge confirm and reject", "token authentication header", "request body size limit",
	"pagination total count", "ready queue ordering", "claim lease expiry",
	"markdown heading chunking", "embedding cache lookup", "fallback when reranker times out",
	"weekly digest contents", "agent template validation", "issue dependency cycle check",
	"export a project overview", "search keyword operators", "archive a document",
	"crash recovery of the search index", "environment variable configuration", "container memory limit",
	"비밀번호는 어떻게 저장하나요", "검색 결과가 비어 있을 때 동작",
}

var liveDocs = []string{
	"Credentials are stored as salted hashes and never written to logs.",
	"A release branch is merged only after review passes on the integration branch.",
	"Backups are taken with a logical dump and uploaded to object storage nightly.",
	"The tokenizer splits Korean text into bigrams and strips common particles.",
	"Embedding vectors have a fixed dimension of 1024 and are indexed with HNSW.",
	"Failed index jobs are retried with backoff and moved to a dead letter state.",
	"Only the assignee or an owner may close an issue.",
	"A document can supersede an older one, which hides the older one by default.",
}

func liveKey(t *testing.T, name string) string {
	t.Helper()
	k := strings.TrimSpace(os.Getenv(name))
	if k == "" {
		t.Skipf("%s is not set", name)
	}
	return k
}

func percentile(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	idx := int(math.Ceil(p*float64(len(s)))) - 1
	return s[max(0, min(idx, len(s)-1))]
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// livePacing reads AGB_LIVE_PACE (a duration slept before every call after
// the first) and AGB_LIVE_QUERY_COUNT (how many of the queries to run). They
// let a rate-limited account run a small sample.
func livePacing(t *testing.T) (func(), int) {
	t.Helper()
	var pace time.Duration
	if v := strings.TrimSpace(os.Getenv("AGB_LIVE_PACE")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			t.Fatalf("AGB_LIVE_PACE: %v", err)
		}
		pace = d
	}
	n := len(liveQueries)
	if v := strings.TrimSpace(os.Getenv("AGB_LIVE_QUERY_COUNT")); v != "" {
		var c int
		if _, err := fmt.Sscanf(v, "%d", &c); err != nil || c < 1 || c > n {
			t.Fatalf("AGB_LIVE_QUERY_COUNT must be 1..%d", n)
		}
		n = c
	}
	first := true
	return func() {
		if !first && pace > 0 {
			time.Sleep(pace)
		}
		first = false
	}, n
}

func liveEmbedRerank(t *testing.T, name string, e pg.Embedder, r pg.Reranker) {
	t.Helper()
	ctx := context.Background()
	wait, count := livePacing(t)
	wait()
	vec, _, err := e.EmbedQuery(ctx, "warm up connection")
	if err != nil || len(vec) != 1024 {
		t.Fatalf("%s EmbedQuery: len=%d err=%v", name, len(vec), err)
	}
	wait()
	docs, u, err := e.EmbedDocuments(ctx, liveDocs)
	if err != nil || len(docs) != len(liveDocs) || len(docs[0]) != 1024 {
		t.Fatalf("%s EmbedDocuments: n=%d err=%v", name, len(docs), err)
	}
	t.Logf("%s documents: n=%d dim=%d tokens=%d latency=%v", name, len(docs), len(docs[0]), u.TotalTokens, u.Latency)

	var embedLat, rerankLat []time.Duration
	rdocs := make([]pg.RerankDocument, len(liveDocs))
	for i, d := range liveDocs {
		rdocs[i] = pg.RerankDocument{ID: fmt.Sprintf("d%d", i), Text: d}
	}
	for _, q := range liveQueries[:count] {
		wait()
		start := time.Now()
		v, _, err := e.EmbedQuery(ctx, q)
		embedLat = append(embedLat, time.Since(start))
		if err != nil || len(v) != 1024 {
			t.Fatalf("%s EmbedQuery(%q): len=%d err=%v", name, q, len(v), err)
		}
		wait()
		start = time.Now()
		res, _, err := r.Rerank(ctx, q, rdocs, 3)
		rerankLat = append(rerankLat, time.Since(start))
		if err != nil || len(res) != 3 {
			t.Fatalf("%s Rerank(%q): n=%d err=%v", name, q, len(res), err)
		}
		if res[0].Score < res[1].Score {
			t.Fatalf("%s rerank not sorted", name)
		}
	}
	t.Logf("%s embed_query n=%d p50=%v p95=%v max=%v", name, len(embedLat), percentile(embedLat, 0.5), percentile(embedLat, 0.95), percentile(embedLat, 1))
	t.Logf("%s rerank(8 docs) n=%d p50=%v p95=%v max=%v", name, len(rerankLat), percentile(rerankLat, 0.5), percentile(rerankLat, 0.95), percentile(rerankLat, 1))
}

func TestLiveOpenRouter(t *testing.T) {
	key := liveKey(t, "AGB_LIVE_OPENROUTER_API_KEY")
	liveEmbedRerank(t, "openrouter",
		NewOpenRouterEmbedder(OpenRouterEmbedderConfig{APIKey: key}),
		NewOpenRouterReranker(OpenRouterRerankerConfig{APIKey: key}))
}

func TestLiveVoyage(t *testing.T) {
	key := liveKey(t, "AGB_LIVE_VOYAGE_API_KEY")
	liveEmbedRerank(t, "voyage",
		NewVoyageEmbedder(VoyageEmbedderConfig{APIKey: key}),
		NewVoyageReranker(VoyageRerankerConfig{APIKey: key}))
}

// TestLiveFallbackWithInvalidPrimaryKey gives Voyage a deliberately invalid
// key so its real API answers with an authentication error.
func TestLiveFallbackWithInvalidPrimaryKey(t *testing.T) {
	key := liveKey(t, "AGB_LIVE_OPENROUTER_API_KEY")
	p, err := NewProviders(ProviderConfig{VoyageAPIKey: "pa-invalid-key-for-fallback-check", OpenRouterAPIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		_, u, err := p.Embedder.EmbedQuery(ctx, liveQueries[i])
		if err != nil || u.Provider != "openrouter" {
			t.Fatalf("call %d: provider=%q err=%v", i, u.Provider, err)
		}
	}
	_, u, err := p.Reranker.Rerank(ctx, liveQueries[0], []pg.RerankDocument{{ID: "a", Text: liveDocs[0]}, {ID: "b", Text: liveDocs[1]}}, 2)
	if err != nil || u.Provider != "openrouter" {
		t.Fatalf("rerank: provider=%q err=%v", u.Provider, err)
	}
	st := p.State.Stats()
	t.Logf("stats after invalid primary key: %+v", st)
	if st.Fallbacks != 1 || st.Skipped < 3 || st.PrimaryCalls != 0 {
		t.Fatalf("circuit did not open as expected: %+v", st)
	}
}

func TestLiveOpenRouterOnlyProviders(t *testing.T) {
	key := liveKey(t, "AGB_LIVE_OPENROUTER_API_KEY")
	p, err := NewProviders(ProviderConfig{OpenRouterAPIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	_, u, err := p.Embedder.EmbedQuery(context.Background(), liveQueries[0])
	if err != nil || u.Provider != "openrouter" || p.Embedder.Provider() != "voyage" {
		t.Fatalf("provider=%q identity=%q err=%v", u.Provider, p.Embedder.Provider(), err)
	}
}

// TestLiveVectorSpaceMatches compares the same inputs embedded by both paths.
// It makes two Voyage calls (one query, one document batch) so it fits a
// rate-limited account.
func TestLiveVectorSpaceMatches(t *testing.T) {
	vk := liveKey(t, "AGB_LIVE_VOYAGE_API_KEY")
	ok := liveKey(t, "AGB_LIVE_OPENROUTER_API_KEY")
	ve := NewVoyageEmbedder(VoyageEmbedderConfig{APIKey: vk})
	oe := NewOpenRouterEmbedder(OpenRouterEmbedderConfig{APIKey: ok})
	ctx := context.Background()
	wait, _ := livePacing(t)
	wait()
	qa, _, err1 := ve.EmbedQuery(ctx, liveQueries[0])
	qb, _, err2 := oe.EmbedQuery(ctx, liveQueries[0])
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	wait()
	da, _, err1 := ve.EmbedDocuments(ctx, liveDocs)
	db, _, err2 := oe.EmbedDocuments(ctx, liveDocs)
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	dmin := 1.0
	for i := range da {
		dmin = math.Min(dmin, cosine(da[i], db[i]))
	}
	qcos := cosine(qa, qb)
	t.Logf("cosine(voyage, openrouter): query=%.6f document min=%.6f over %d documents", qcos, dmin, len(da))
	if qcos < 0.99 || dmin < 0.99 {
		t.Fatalf("vector spaces differ: query=%.4f doc min=%.4f", qcos, dmin)
	}
}

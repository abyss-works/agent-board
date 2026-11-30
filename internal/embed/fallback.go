package embed

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/wsk0715/agent-board/internal/store/pg"
)

// Fallback defaults.
const (
	DefaultFallbackQueryTimeout = 600 * time.Millisecond
	DefaultFallbackIndexTimeout = 10 * time.Second
	DefaultFallbackAuthCooldown = 10 * time.Minute
	DefaultFallbackSoftCooldown = 30 * time.Second
)

// FallbackConfig tunes the primary-to-secondary model call fallback.
type FallbackConfig struct {
	// QueryTimeout bounds the primary call on the query path (query embedding,
	// rerank). IndexTimeout bounds it on the index path (document embedding).
	QueryTimeout time.Duration
	IndexTimeout time.Duration
	// AuthCooldown is how long the primary is skipped after an authentication
	// or balance failure; SoftCooldown after a rate limit, server error,
	// transport error, or timeout.
	AuthCooldown time.Duration
	SoftCooldown time.Duration
	// Now overrides the clock in tests.
	Now func() time.Time
	// OnFallback is called when a call moves to the secondary path. It must
	// not log credentials; the event carries none.
	OnFallback func(FallbackEvent)
}

// FallbackEvent describes one move from the primary to the secondary path.
type FallbackEvent struct {
	Operation string
	From      string
	To        string
	Reason    string
}

// FallbackStats counts calls by the path that served them.
type FallbackStats struct {
	PrimaryCalls   int64
	SecondaryCalls int64
	Fallbacks      int64
	Skipped        int64
}

// FallbackState holds the cooldown state shared by the embedder and the
// reranker. It lives in process memory only.
type FallbackState struct {
	cfg FallbackConfig

	mu        sync.Mutex
	hardUntil time.Time
	softUntil time.Time
	stats     FallbackStats
}

// NewFallbackState applies defaults to cfg.
func NewFallbackState(cfg FallbackConfig) *FallbackState {
	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = DefaultFallbackQueryTimeout
	}
	if cfg.IndexTimeout <= 0 {
		cfg.IndexTimeout = DefaultFallbackIndexTimeout
	}
	if cfg.AuthCooldown <= 0 {
		cfg.AuthCooldown = DefaultFallbackAuthCooldown
	}
	if cfg.SoftCooldown <= 0 {
		cfg.SoftCooldown = DefaultFallbackSoftCooldown
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &FallbackState{cfg: cfg}
}

// Stats returns a copy of the call counters.
func (s *FallbackState) Stats() FallbackStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

func (s *FallbackState) primaryAvailable() bool {
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	return !now.Before(s.hardUntil) && !now.Before(s.softUntil)
}

func (s *FallbackState) trip(hard bool) {
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if hard {
		s.hardUntil = now.Add(s.cfg.AuthCooldown)
	} else {
		s.softUntil = now.Add(s.cfg.SoftCooldown)
	}
}

func (s *FallbackState) count(f func(*FallbackStats)) {
	s.mu.Lock()
	f(&s.stats)
	s.mu.Unlock()
}

// classifyFallback reports whether err moves the call to the secondary path
// and whether it opens the long (credential or balance) cooldown.
func classifyFallback(err error) (fallback, hard bool, reason string) {
	var ae *APIError
	if !errors.As(err, &ae) {
		return true, false, "error"
	}
	switch {
	case errors.Is(err, ErrInvalidConfig):
		return true, true, "not_configured"
	case ae.StatusCode == http.StatusUnauthorized, ae.StatusCode == http.StatusPaymentRequired, ae.StatusCode == http.StatusForbidden:
		return true, true, fmt.Sprintf("http_%d", ae.StatusCode)
	case ae.StatusCode == http.StatusTooManyRequests:
		return true, false, "http_429"
	case ae.StatusCode >= 500 || ae.StatusCode == http.StatusRequestTimeout:
		return true, false, fmt.Sprintf("http_%d", ae.StatusCode)
	case ae.StatusCode == 0 && ae.Timeout:
		return true, false, "timeout"
	case ae.StatusCode == 0:
		return true, false, "transport"
	}
	return false, false, ""
}

func fallbackCall[T any](
	ctx context.Context,
	s *FallbackState,
	op string,
	timeout time.Duration,
	primaryName, secondaryName string,
	primary, secondary func(context.Context) (T, pg.Usage, error),
) (T, pg.Usage, error) {
	var zero T
	if primary != nil && secondary == nil {
		// A single provider has nothing to fall back to, so no extra cap.
		res, u, err := primary(ctx)
		if err != nil {
			return zero, u, err
		}
		s.count(func(st *FallbackStats) { st.PrimaryCalls++ })
		u.Provider = primaryName
		return res, u, nil
	}
	if primary != nil && s.primaryAvailable() {
		pctx, cancel := context.WithTimeout(ctx, timeout)
		res, u, err := primary(pctx)
		cancel()
		if err == nil {
			s.count(func(st *FallbackStats) { st.PrimaryCalls++ })
			u.Provider = primaryName
			return res, u, nil
		}
		if ctx.Err() != nil {
			return zero, u, err
		}
		fb, hard, reason := classifyFallback(err)
		if pctx.Err() != nil && reason == "error" {
			fb, reason = true, "timeout"
		}
		if !fb {
			return zero, u, err
		}
		s.trip(hard)
		s.count(func(st *FallbackStats) { st.Fallbacks++ })
		if s.cfg.OnFallback != nil {
			s.cfg.OnFallback(FallbackEvent{Operation: op, From: primaryName, To: secondaryName, Reason: reason})
		}
	} else if primary != nil {
		s.count(func(st *FallbackStats) { st.Skipped++ })
	}
	if secondary == nil {
		return zero, pg.Usage{}, &APIError{Provider: primaryName, Operation: op, Message: primaryName + " " + op + ": no provider configured", Sentinels: []error{ErrInvalidConfig}}
	}
	res, u, err := secondary(ctx)
	if err != nil {
		return zero, u, err
	}
	s.count(func(st *FallbackStats) { st.SecondaryCalls++ })
	u.Provider = secondaryName
	return res, u, nil
}

// FallbackEmbedder embeds with the primary adapter and falls back to the
// secondary one. Both must serve the same model and dimension so vectors share
// one space; it reports the primary identity (provider "voyage") either way.
type FallbackEmbedder struct {
	primary, secondary pg.Embedder
	state              *FallbackState
}

// NewFallbackEmbedder validates that the two adapters share a vector space.
// Either adapter may be nil, but not both.
func NewFallbackEmbedder(primary, secondary pg.Embedder, state *FallbackState) (*FallbackEmbedder, error) {
	if primary == nil && secondary == nil {
		return nil, fmt.Errorf("%w: no embedding provider", ErrInvalidConfig)
	}
	if primary != nil && secondary != nil {
		if primary.Dimensions() != secondary.Dimensions() {
			return nil, fmt.Errorf("%w: embedding dimensions differ between providers (%d vs %d)", ErrInvalidConfig, primary.Dimensions(), secondary.Dimensions())
		}
		if CanonicalModel(primary.Model()) != CanonicalModel(secondary.Model()) {
			return nil, fmt.Errorf("%w: embedding models differ between providers (%q vs %q)", ErrInvalidConfig, CanonicalModel(primary.Model()), CanonicalModel(secondary.Model()))
		}
	}
	if state == nil {
		state = NewFallbackState(FallbackConfig{})
	}
	return &FallbackEmbedder{primary: primary, secondary: secondary, state: state}, nil
}

func (e *FallbackEmbedder) ref() pg.Embedder {
	if e.primary != nil {
		return e.primary
	}
	return e.secondary
}

// Provider returns the vector-space owner, always "voyage".
func (e *FallbackEmbedder) Provider() string { return VoyageProvider }

// Model returns the canonical model name shared by both providers.
func (e *FallbackEmbedder) Model() string { return CanonicalModel(e.ref().Model()) }

// Dimensions returns the shared vector dimension.
func (e *FallbackEmbedder) Dimensions() int { return e.ref().Dimensions() }

// EmbedDocuments embeds on the index path.
func (e *FallbackEmbedder) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, pg.Usage, error) {
	return fallbackCall(ctx, e.state, "embed", e.state.cfg.IndexTimeout, VoyageProvider, OpenRouterProvider,
		fn(e.primary, func(c context.Context, p pg.Embedder) ([][]float32, pg.Usage, error) {
			return p.EmbedDocuments(c, texts)
		}),
		fn(e.secondary, func(c context.Context, p pg.Embedder) ([][]float32, pg.Usage, error) {
			return p.EmbedDocuments(c, texts)
		}))
}

// EmbedQuery embeds on the query path.
func (e *FallbackEmbedder) EmbedQuery(ctx context.Context, query string) ([]float32, pg.Usage, error) {
	return fallbackCall(ctx, e.state, "embed", e.state.cfg.QueryTimeout, VoyageProvider, OpenRouterProvider,
		fn(e.primary, func(c context.Context, p pg.Embedder) ([]float32, pg.Usage, error) { return p.EmbedQuery(c, query) }),
		fn(e.secondary, func(c context.Context, p pg.Embedder) ([]float32, pg.Usage, error) { return p.EmbedQuery(c, query) }))
}

func fn[P any, T any](p P, call func(context.Context, P) (T, pg.Usage, error)) func(context.Context) (T, pg.Usage, error) {
	if any(p) == nil {
		return nil
	}
	return func(c context.Context) (T, pg.Usage, error) { return call(c, p) }
}

// FallbackReranker reranks with the primary adapter and falls back to the
// secondary one on the query path.
type FallbackReranker struct {
	primary, secondary pg.Reranker
	state              *FallbackState
}

// NewFallbackReranker validates that both adapters serve the same model.
// Either adapter may be nil, but not both.
func NewFallbackReranker(primary, secondary pg.Reranker, state *FallbackState) (*FallbackReranker, error) {
	if primary == nil && secondary == nil {
		return nil, fmt.Errorf("%w: no rerank provider", ErrInvalidConfig)
	}
	if primary != nil && secondary != nil && CanonicalModel(primary.Model()) != CanonicalModel(secondary.Model()) {
		return nil, fmt.Errorf("%w: rerank models differ between providers (%q vs %q)", ErrInvalidConfig, CanonicalModel(primary.Model()), CanonicalModel(secondary.Model()))
	}
	if state == nil {
		state = NewFallbackState(FallbackConfig{})
	}
	return &FallbackReranker{primary: primary, secondary: secondary, state: state}, nil
}

// Provider returns "voyage", the owner of the scoring scale.
func (r *FallbackReranker) Provider() string { return VoyageProvider }

// Model returns the canonical model name shared by both providers.
func (r *FallbackReranker) Model() string {
	if r.primary != nil {
		return CanonicalModel(r.primary.Model())
	}
	return CanonicalModel(r.secondary.Model())
}

// Rerank scores docs on the query path.
func (r *FallbackReranker) Rerank(ctx context.Context, query string, docs []pg.RerankDocument, topK int) ([]pg.RerankResult, pg.Usage, error) {
	return fallbackCall(ctx, r.state, "rerank", r.state.cfg.QueryTimeout, VoyageProvider, OpenRouterProvider,
		fn(r.primary, func(c context.Context, p pg.Reranker) ([]pg.RerankResult, pg.Usage, error) {
			return p.Rerank(c, query, docs, topK)
		}),
		fn(r.secondary, func(c context.Context, p pg.Reranker) ([]pg.RerankResult, pg.Usage, error) {
			return p.Rerank(c, query, docs, topK)
		}))
}

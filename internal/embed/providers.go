package embed

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/wsk0715/agent-board/internal/store/pg"
)

// ProviderConfig selects the model providers for semantic search. Voyage is
// the primary and OpenRouter the fallback; either may be absent.
type ProviderConfig struct {
	VoyageAPIKey          string
	VoyageBaseURL         string
	VoyageEmbedModel      string
	VoyageRerankModel     string
	OpenRouterAPIKey      string
	OpenRouterBaseURL     string
	OpenRouterEmbedModel  string
	OpenRouterRerankModel string
	// RerankTimeout is the per-request timeout of the rerank adapters.
	RerankTimeout time.Duration

	QueryTimeout time.Duration
	IndexTimeout time.Duration
	AuthCooldown time.Duration
	SoftCooldown time.Duration

	Logger *slog.Logger
}

// Providers is the embedder and reranker pair plus the shared fallback state.
type Providers struct {
	Embedder pg.Embedder
	Reranker pg.Reranker
	State    *FallbackState
}

// NewProviders builds the embedder and reranker for the configured keys. It
// returns nil when neither key is set. A single configured key runs without a
// fallback; both keys must name the same model and dimension.
func NewProviders(cfg ProviderConfig) (*Providers, error) {
	voyageKey := strings.TrimSpace(cfg.VoyageAPIKey)
	routerKey := strings.TrimSpace(cfg.OpenRouterAPIKey)
	if voyageKey == "" && routerKey == "" {
		return nil, nil
	}
	state := NewFallbackState(FallbackConfig{
		QueryTimeout: cfg.QueryTimeout,
		IndexTimeout: cfg.IndexTimeout,
		AuthCooldown: cfg.AuthCooldown,
		SoftCooldown: cfg.SoftCooldown,
		OnFallback: func(ev FallbackEvent) {
			if cfg.Logger != nil {
				cfg.Logger.Warn("model provider fallback", "operation", ev.Operation, "from", ev.From, "to", ev.To, "reason", ev.Reason)
			}
		},
	})

	var ve, re pg.Embedder
	var vr, rr pg.Reranker
	if voyageKey != "" {
		ve = NewVoyageEmbedder(VoyageEmbedderConfig{BaseURL: cfg.VoyageBaseURL, APIKey: voyageKey, Model: cfg.VoyageEmbedModel})
		vr = NewVoyageReranker(VoyageRerankerConfig{BaseURL: cfg.VoyageBaseURL, APIKey: voyageKey, Model: cfg.VoyageRerankModel, Timeout: cfg.RerankTimeout})
	}
	if routerKey != "" {
		re = NewOpenRouterEmbedder(OpenRouterEmbedderConfig{BaseURL: cfg.OpenRouterBaseURL, APIKey: routerKey, Model: cfg.OpenRouterEmbedModel})
		rr = NewOpenRouterReranker(OpenRouterRerankerConfig{BaseURL: cfg.OpenRouterBaseURL, APIKey: routerKey, Model: cfg.OpenRouterRerankModel, Timeout: cfg.RerankTimeout})
	}
	emb, err := NewFallbackEmbedder(ve, re, state)
	if err != nil {
		return nil, fmt.Errorf("embedding providers: %w", err)
	}
	rer, err := NewFallbackReranker(vr, rr, state)
	if err != nil {
		return nil, fmt.Errorf("rerank providers: %w", err)
	}
	return &Providers{Embedder: emb, Reranker: rer, State: state}, nil
}

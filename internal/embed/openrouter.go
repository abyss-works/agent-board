package embed

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/wsk0715/agent-board/internal/store/pg"
)

// OpenRouter adapter defaults. The models are the same Voyage models served
// through OpenRouter, so vectors share one space with the direct adapter.
const (
	OpenRouterProvider               = "openrouter"
	DefaultOpenRouterBaseURL         = "https://openrouter.ai/api/v1"
	DefaultOpenRouterEmbedModel      = "mongodb/voyage-4"
	DefaultOpenRouterRerankModel     = "mongodb/rerank-3-lite"
	DefaultOpenRouterEmbedDimensions = 1024
	DefaultOpenRouterEmbedTimeout    = 15 * time.Second
	DefaultOpenRouterRerankTimeout   = 5 * time.Second
)

var (
	_ pg.Embedder = (*OpenRouterEmbedder)(nil)
	_ pg.Reranker = (*OpenRouterReranker)(nil)
)

// CanonicalModel strips the vendor prefix of a routed model name
// ("mongodb/voyage-4" -> "voyage-4").
func CanonicalModel(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[i+1:]
	}
	return name
}

func providerErr(provider, op, msg string, sentinel error) *APIError {
	return &APIError{Provider: provider, Operation: op, Message: msg, Sentinels: []error{sentinel}}
}

// OpenRouterEmbedderConfig configures the OpenRouter embeddings adapter.
type OpenRouterEmbedderConfig struct {
	BaseURL        string
	APIKey         string
	Model          string
	Dimensions     int
	Timeout        time.Duration
	MaxRetries     int
	RetryBaseDelay time.Duration
	HTTPClient     *http.Client
}

// OpenRouterEmbedder calls OpenRouter's /embeddings endpoint.
type OpenRouterEmbedder struct {
	baseURL        string
	apiKey         string
	model          string
	dimensions     int
	timeout        time.Duration
	maxRetries     int
	retryBaseDelay time.Duration
	httpClient     *http.Client
	configErr      error
}

// NewOpenRouterEmbedder builds an adapter with safe defaults. The API key is
// trimmed and kept only in memory.
func NewOpenRouterEmbedder(cfg OpenRouterEmbedderConfig) *OpenRouterEmbedder {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultOpenRouterBaseURL
	}
	apiKey := strings.TrimSpace(cfg.APIKey)
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultOpenRouterEmbedModel
	}
	dims := cfg.Dimensions
	if dims <= 0 {
		dims = DefaultOpenRouterEmbedDimensions
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultOpenRouterEmbedTimeout
	}
	delay := cfg.RetryBaseDelay
	if delay <= 0 {
		delay = DefaultVoyageRetryBaseDelay
	}
	return &OpenRouterEmbedder{
		baseURL:        baseURL,
		apiKey:         apiKey,
		model:          model,
		dimensions:     dims,
		timeout:        timeout,
		maxRetries:     max(cfg.MaxRetries, 0),
		retryBaseDelay: delay,
		httpClient:     hardenVoyageHTTPClient(cfg.HTTPClient, timeout),
		configErr:      validateVoyageConfig(baseURL, apiKey),
	}
}

// Provider returns "openrouter".
func (e *OpenRouterEmbedder) Provider() string { return OpenRouterProvider }

// Model returns the routed model name.
func (e *OpenRouterEmbedder) Model() string { return e.model }

// Dimensions returns the configured vector dimension.
func (e *OpenRouterEmbedder) Dimensions() int { return e.dimensions }

// EmbedDocuments embeds document chunks.
func (e *OpenRouterEmbedder) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, pg.Usage, error) {
	if len(texts) == 0 {
		return nil, pg.Usage{}, nil
	}
	return e.embed(ctx, texts, "document")
}

// EmbedQuery embeds a search query.
func (e *OpenRouterEmbedder) EmbedQuery(ctx context.Context, query string) ([]float32, pg.Usage, error) {
	vecs, usage, err := e.embed(ctx, []string{query}, "query")
	if err != nil {
		return nil, usage, err
	}
	if len(vecs) != 1 {
		return nil, usage, providerErr(OpenRouterProvider, "embed",
			fmt.Sprintf("openrouter embed returned %d vectors for 1 query", len(vecs)), ErrUpstream)
	}
	return vecs[0], usage, nil
}

type openRouterEmbedRequest struct {
	Model      string   `json:"model"`
	Input      []string `json:"input"`
	Dimensions int      `json:"dimensions"`
	InputType  string   `json:"input_type"`
}

type openRouterEmbedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage struct {
		PromptTokens int `json:"prompt_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (e *OpenRouterEmbedder) embed(ctx context.Context, texts []string, inputType string) ([][]float32, pg.Usage, error) {
	const op = "embed"
	if e.configErr != nil {
		return nil, pg.Usage{}, providerErr(OpenRouterProvider, op, sanitizeText("openrouter embed: "+e.configErr.Error(), e.apiKey), ErrInvalidConfig)
	}
	if e.apiKey == "" {
		return nil, pg.Usage{}, providerErr(OpenRouterProvider, op, "openrouter embed: API key is not configured", ErrInvalidConfig)
	}
	body, err := json.Marshal(openRouterEmbedRequest{Model: e.model, Input: texts, Dimensions: e.dimensions, InputType: inputType})
	if err != nil {
		return nil, pg.Usage{}, fmt.Errorf("encode openrouter embed request: %w", err)
	}
	start := time.Now()
	raw, err := doProviderJSON(ctx, OpenRouterProvider, e.httpClient, e.baseURL+"/embeddings", e.apiKey, body, op, e.timeout, e.maxRetries, e.retryBaseDelay)
	usage := pg.Usage{Latency: time.Since(start)}
	if err != nil {
		return nil, usage, err
	}
	var out openRouterEmbedResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, usage, providerErr(OpenRouterProvider, op, sanitizeText("openrouter embed: decode response: "+err.Error(), e.apiKey), ErrUpstream)
	}
	if out.Error != nil && strings.TrimSpace(out.Error.Message) != "" {
		return nil, usage, providerErr(OpenRouterProvider, op, "openrouter embed: "+shorten(sanitizeText(out.Error.Message, e.apiKey), 200), ErrUpstream)
	}
	if len(out.Data) != len(texts) {
		return nil, usage, providerErr(OpenRouterProvider, op,
			fmt.Sprintf("openrouter embed: returned %d vectors for %d inputs", len(out.Data), len(texts)), ErrUpstream)
	}
	vecs := make([][]float32, len(texts))
	for _, item := range out.Data {
		if item.Index < 0 || item.Index >= len(texts) || vecs[item.Index] != nil {
			return nil, usage, providerErr(OpenRouterProvider, op, fmt.Sprintf("openrouter embed: unexpected index %d", item.Index), ErrUpstream)
		}
		if err := ValidateVector(item.Embedding, e.dimensions); err != nil {
			return nil, usage, providerErr(OpenRouterProvider, op, fmt.Sprintf("openrouter embed: vector[%d]: %v", item.Index, err), ErrDimensionMismatch)
		}
		vecs[item.Index] = item.Embedding
	}
	usage.PromptTokens = out.Usage.PromptTokens
	usage.TotalTokens = out.Usage.TotalTokens
	if usage.PromptTokens == 0 {
		usage.PromptTokens = usage.TotalTokens
	}
	return vecs, usage, nil
}

// OpenRouterRerankerConfig configures the OpenRouter rerank adapter.
type OpenRouterRerankerConfig struct {
	BaseURL        string
	APIKey         string
	Model          string
	Timeout        time.Duration
	MaxRetries     int
	RetryBaseDelay time.Duration
	HTTPClient     *http.Client
}

// OpenRouterReranker calls OpenRouter's /rerank endpoint.
type OpenRouterReranker struct {
	baseURL        string
	apiKey         string
	model          string
	timeout        time.Duration
	maxRetries     int
	retryBaseDelay time.Duration
	httpClient     *http.Client
	configErr      error
}

// NewOpenRouterReranker builds an adapter with safe defaults.
func NewOpenRouterReranker(cfg OpenRouterRerankerConfig) *OpenRouterReranker {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultOpenRouterBaseURL
	}
	apiKey := strings.TrimSpace(cfg.APIKey)
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultOpenRouterRerankModel
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultOpenRouterRerankTimeout
	}
	delay := cfg.RetryBaseDelay
	if delay <= 0 {
		delay = DefaultVoyageRetryBaseDelay
	}
	return &OpenRouterReranker{
		baseURL:        baseURL,
		apiKey:         apiKey,
		model:          model,
		timeout:        timeout,
		maxRetries:     max(cfg.MaxRetries, 0),
		retryBaseDelay: delay,
		httpClient:     hardenVoyageHTTPClient(cfg.HTTPClient, timeout),
		configErr:      validateVoyageConfig(baseURL, apiKey),
	}
}

// Provider returns "openrouter".
func (r *OpenRouterReranker) Provider() string { return OpenRouterProvider }

// Model returns the routed model name.
func (r *OpenRouterReranker) Model() string { return r.model }

type openRouterRerankRequest struct {
	Model     string   `json:"model"`
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
	TopN      int      `json:"top_n,omitempty"`
}

type openRouterRerankResponse struct {
	Results []struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
	} `json:"results"`
	Usage struct {
		TotalTokens int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Rerank scores docs against query and returns them by descending score.
func (r *OpenRouterReranker) Rerank(ctx context.Context, query string, docs []pg.RerankDocument, topK int) ([]pg.RerankResult, pg.Usage, error) {
	const op = "rerank"
	if len(docs) == 0 {
		return nil, pg.Usage{}, nil
	}
	if r.configErr != nil {
		return nil, pg.Usage{}, providerErr(OpenRouterProvider, op, sanitizeText("openrouter rerank: "+r.configErr.Error(), r.apiKey), ErrInvalidConfig)
	}
	if r.apiKey == "" {
		return nil, pg.Usage{}, providerErr(OpenRouterProvider, op, "openrouter rerank: API key is not configured", ErrInvalidConfig)
	}
	texts := make([]string, len(docs))
	for i, d := range docs {
		texts[i] = d.Text
	}
	payload := openRouterRerankRequest{Model: r.model, Query: query, Documents: texts}
	if topK > 0 {
		payload.TopN = min(topK, len(docs))
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, pg.Usage{}, fmt.Errorf("encode openrouter rerank request: %w", err)
	}
	start := time.Now()
	raw, err := doProviderJSON(ctx, OpenRouterProvider, r.httpClient, r.baseURL+"/rerank", r.apiKey, body, op, r.timeout, r.maxRetries, r.retryBaseDelay)
	usage := pg.Usage{Latency: time.Since(start)}
	if err != nil {
		return nil, usage, err
	}
	var out openRouterRerankResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, usage, providerErr(OpenRouterProvider, op, sanitizeText("openrouter rerank: decode response: "+err.Error(), r.apiKey), ErrUpstream)
	}
	if out.Error != nil && strings.TrimSpace(out.Error.Message) != "" {
		return nil, usage, providerErr(OpenRouterProvider, op, "openrouter rerank: "+shorten(sanitizeText(out.Error.Message, r.apiKey), 200), ErrUpstream)
	}
	if len(out.Results) == 0 {
		return nil, usage, providerErr(OpenRouterProvider, op, "openrouter rerank: upstream returned empty results for non-empty documents", ErrUpstream)
	}
	seen := make(map[int]bool, len(out.Results))
	results := make([]pg.RerankResult, 0, len(out.Results))
	for _, item := range out.Results {
		if item.Index < 0 || item.Index >= len(docs) || seen[item.Index] {
			return nil, usage, providerErr(OpenRouterProvider, op, fmt.Sprintf("openrouter rerank: unexpected index %d", item.Index), ErrUpstream)
		}
		seen[item.Index] = true
		results = append(results, pg.RerankResult{Index: item.Index, ID: docs[item.Index].ID, Score: item.RelevanceScore})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score == results[j].Score {
			return results[i].Index < results[j].Index
		}
		return results[i].Score > results[j].Score
	})
	if topK > 0 && len(results) > topK {
		results = results[:topK]
	}
	usage.TotalTokens = out.Usage.TotalTokens
	usage.PromptTokens = out.Usage.TotalTokens
	return results, usage, nil
}

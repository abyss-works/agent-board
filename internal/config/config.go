// Package config reads server settings from AGB_* environment variables.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
)

// DefaultDBMaxConns is the default PostgreSQL connection pool size when
// AGB_DATABASE_URL is configured and AGB_DB_MAX_CONNS is unset.
const (
	DefaultDBMaxConns              = 16
	MaxDBMaxConns                  = 1000
	DefaultContextConfidenceCutoff = 0.15
	DefaultRerankTimeout           = 1500 * time.Millisecond

	// AuthModeRequired requires credentials on authenticated endpoints (default).
	AuthModeRequired = "required"
	// AuthModeNone disables credential checks on API endpoints.
	AuthModeNone = "none"
)

// Config is the complete server configuration.
type Config struct {
	Addr        string
	DataDir     string
	DatabaseURL string // PostgreSQL connection URL; empty keeps SQLite mode
	DBMaxConns  int    // PostgreSQL connection pool limit
	AuthMode    string // "required" (default) or "none"
	Token       string
	Actors      []model.Actor
	WebDir      string // folder with the built web client; empty means it is not served
	Backup      Backup
	// Embedding configures the search by meaning; it is off without an API key.
	Embedding Embedding
	// ContextEngine configures PostgreSQL hybrid retrieval, embedding, and reranking.
	ContextEngine ContextEngine
	// SeedTokens are per-actor secrets a local server registers at startup,
	// so agent actors can authenticate without a browser login. Empty for a
	// remote server.
	SeedTokens map[string]string
	// LocalMode reports whether the server was started with --local.
	LocalMode bool
}

// ContextEngine configures optional external model adapters and retrieval
// tuning for the PostgreSQL context query engine.
type ContextEngine struct {
	VoyageAPIKey          string
	VoyageBaseURL         string
	VoyageEmbedModel      string
	VoyageRerankModel     string
	OpenRouterAPIKey      string
	OpenRouterBaseURL     string
	OpenRouterEmbedModel  string
	OpenRouterRerankModel string
	// Fallback tuning; zero keeps the adapter defaults.
	EmbedQueryTimeout time.Duration
	EmbedIndexTimeout time.Duration
	EmbedAuthCooldown time.Duration
	EmbedSoftCooldown time.Duration
	// Retrieval tuning; zero keeps the engine defaults (40 chunks per channel,
	// 25 pool items, no neighbor expansion, plain chunk headers).
	ChannelLimit            int
	PoolLimit               int
	ExpandTop               int
	ExpandMax               int
	IndexHeaderTags         bool
	ContextConfidenceCutoff float64
	RerankTimeout           time.Duration
}

// VoyageEnabled reports whether Voyage AI credentials are configured.
func (c ContextEngine) VoyageEnabled() bool { return c.VoyageAPIKey != "" }

// OpenRouterEnabled reports whether OpenRouter credentials are configured.
func (c ContextEngine) OpenRouterEnabled() bool { return c.OpenRouterAPIKey != "" }

// SemanticEnabled reports whether any model provider is configured. Without
// one the server runs keyword search only.
func (c ContextEngine) SemanticEnabled() bool { return c.VoyageEnabled() || c.OpenRouterEnabled() }

// UsePostgres reports whether the server is configured to run on PostgreSQL.
func (c *Config) UsePostgres() bool { return c.DatabaseURL != "" }

// Backup configures the periodic snapshot upload. It is off until a bucket
// is named.
type Backup struct {
	Bucket          string
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	Prefix          string
	Interval        time.Duration
	Retention       time.Duration
}

// Enabled reports whether backups should run.
func (b Backup) Enabled() bool { return b.Bucket != "" }

// Embedding configures the embeddings API behind the search by meaning. It is
// off until an API key is set; then URL and Model are required.
type Embedding struct {
	APIKey      string
	URL         string // full endpoint URL of an OpenAI compatible embeddings API
	Model       string
	QueryPrefix string // prepended to the query text only
	Interval    time.Duration
	// QueryTimeout bounds the retry attempt of the query embedding; the
	// first attempt is shorter and both share a total limit.
	QueryTimeout time.Duration
	// Provider is a JSON object sent as the "provider" field of each
	// embeddings request; nil leaves the field out.
	Provider json.RawMessage
}

// Enabled reports whether the search by meaning should run.
func (e Embedding) Enabled() bool { return e.APIKey != "" }

// MinTokenLength is the shortest AGB_TOKEN the server accepts.
const MinTokenLength = 32

var defaultActors = []model.Actor{
	{ID: "owner", Kind: model.ActorUser},
	{ID: "claude", Kind: model.ActorAgent},
	{ID: "codex", Kind: model.ActorAgent},
	{ID: "gemini", Kind: model.ActorAgent},
	{ID: "system", Kind: model.ActorUser},
}

// DefaultActors returns a fresh copy of the default actor list used when
// AGB_ACTORS is unset or empty.
func DefaultActors() []model.Actor {
	out := make([]model.Actor, len(defaultActors))
	copy(out, defaultActors)
	return out
}

// Load reads the configuration through getenv (usually os.Getenv).
func Load(getenv func(string) string) (*Config, error) {
	cfg := &Config{
		Addr:        getenv("AGB_ADDR"),
		DataDir:     getenv("AGB_DATA_DIR"),
		DatabaseURL: strings.TrimSpace(getenv("AGB_DATABASE_URL")),
		DBMaxConns:  DefaultDBMaxConns,
		Token:       getenv("AGB_TOKEN"),
		WebDir:      getenv("AGB_WEB_DIR"),
		Backup: Backup{
			Bucket:          getenv("AGB_BACKUP_BUCKET"),
			Endpoint:        getenv("AGB_BACKUP_ENDPOINT"),
			AccessKeyID:     getenv("AGB_BACKUP_ACCESS_KEY_ID"),
			SecretAccessKey: getenv("AGB_BACKUP_SECRET_ACCESS_KEY"),
			Prefix:          getenv("AGB_BACKUP_PREFIX"),
			Interval:        time.Hour,
			Retention:       672 * time.Hour,
		},
		Embedding: Embedding{
			APIKey:       getenv("AGB_EMBEDDING_API_KEY"),
			URL:          getenv("AGB_EMBEDDING_URL"),
			Model:        getenv("AGB_EMBEDDING_MODEL"),
			QueryPrefix:  strings.ReplaceAll(getenv("AGB_EMBEDDING_QUERY_PREFIX"), `\n`, "\n"),
			Interval:     time.Minute,
			QueryTimeout: 10 * time.Second,
		},
		ContextEngine: ContextEngine{
			VoyageAPIKey:            strings.TrimSpace(getenv("AGB_VOYAGE_API_KEY")),
			VoyageBaseURL:           strings.TrimSpace(getenv("AGB_VOYAGE_BASE_URL")),
			VoyageEmbedModel:        strings.TrimSpace(getenv("AGB_VOYAGE_EMBED_MODEL")),
			VoyageRerankModel:       strings.TrimSpace(getenv("AGB_VOYAGE_RERANK_MODEL")),
			OpenRouterAPIKey:        strings.TrimSpace(getenv("AGB_OPENROUTER_API_KEY")),
			OpenRouterBaseURL:       strings.TrimSpace(getenv("AGB_OPENROUTER_BASE_URL")),
			OpenRouterEmbedModel:    strings.TrimSpace(getenv("AGB_OPENROUTER_EMBED_MODEL")),
			OpenRouterRerankModel:   strings.TrimSpace(getenv("AGB_OPENROUTER_RERANK_MODEL")),
			ContextConfidenceCutoff: DefaultContextConfidenceCutoff,
			RerankTimeout:           DefaultRerankTimeout,
		},
	}
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:8420"
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "./data"
	}
	if cfg.Backup.Prefix == "" {
		cfg.Backup.Prefix = "agb"
	}

	var errs []error
	if rawAuthMode := strings.TrimSpace(getenv("AGB_AUTH_MODE")); rawAuthMode == "" {
		cfg.AuthMode = AuthModeRequired
	} else {
		switch strings.ToLower(rawAuthMode) {
		case AuthModeRequired:
			cfg.AuthMode = AuthModeRequired
		case AuthModeNone:
			cfg.AuthMode = AuthModeNone
		default:
			errs = append(errs, fmt.Errorf("AGB_AUTH_MODE must be %q or %q, got %q", AuthModeRequired, AuthModeNone, previewValue(rawAuthMode)))
		}
	}
	if cfg.Token != "" && len(cfg.Token) < MinTokenLength {
		errs = append(errs, fmt.Errorf("AGB_TOKEN must be at least %d characters", MinTokenLength))
	}

	if rawActors := getenv("AGB_ACTORS"); strings.TrimSpace(rawActors) == "" {
		cfg.Actors = DefaultActors()
	} else {
		actors, err := parseActors(rawActors)
		if err != nil {
			errs = append(errs, err)
		}
		cfg.Actors = actors
	}

	if cfg.DatabaseURL != "" {
		if err := validateDatabaseURL(cfg.DatabaseURL); err != nil {
			errs = append(errs, err)
		}
	}
	if v := strings.TrimSpace(getenv("AGB_DB_MAX_CONNS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxDBMaxConns {
			errs = append(errs, fmt.Errorf("AGB_DB_MAX_CONNS must be an integer between 1 and %d, got %q", MaxDBMaxConns, previewValue(v)))
		} else {
			cfg.DBMaxConns = n
		}
	}

	if cfg.WebDir != "" {
		if info, err := os.Stat(cfg.WebDir); err != nil || !info.IsDir() {
			errs = append(errs, fmt.Errorf("AGB_WEB_DIR must be an existing directory, got %q", previewValue(cfg.WebDir)))
		}
	}

	if v := getenv("AGB_BACKUP_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("AGB_BACKUP_INTERVAL must be a positive duration, got %q", previewValue(v)))
		} else {
			cfg.Backup.Interval = d
		}
	}
	if v := getenv("AGB_BACKUP_RETENTION"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("AGB_BACKUP_RETENTION must be a positive duration, got %q", previewValue(v)))
		} else {
			cfg.Backup.Retention = d
		}
	}
	if cfg.Backup.Enabled() {
		if cfg.Backup.Endpoint == "" {
			errs = append(errs, errors.New("AGB_BACKUP_ENDPOINT is required when AGB_BACKUP_BUCKET is set"))
		}
		if cfg.Backup.AccessKeyID == "" || cfg.Backup.SecretAccessKey == "" {
			errs = append(errs, errors.New("AGB_BACKUP_ACCESS_KEY_ID and AGB_BACKUP_SECRET_ACCESS_KEY are required when AGB_BACKUP_BUCKET is set"))
		}
	}
	if v := getenv("AGB_EMBEDDING_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("AGB_EMBEDDING_INTERVAL must be a positive duration, got %q", previewValue(v)))
		} else {
			cfg.Embedding.Interval = d
		}
	}
	if v := getenv("AGB_EMBEDDING_QUERY_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("AGB_EMBEDDING_QUERY_TIMEOUT must be a positive duration, got %q", previewValue(v)))
		} else {
			cfg.Embedding.QueryTimeout = d
		}
	}
	if v := getenv("AGB_EMBEDDING_PROVIDER"); v != "" {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(v), &obj); err != nil || obj == nil {
			errs = append(errs, fmt.Errorf("AGB_EMBEDDING_PROVIDER must be a JSON object, got %q", previewValue(v)))
		} else {
			cfg.Embedding.Provider = json.RawMessage(v)
		}
	}
	if cfg.Embedding.Enabled() {
		if cfg.Embedding.URL == "" {
			errs = append(errs, errors.New("AGB_EMBEDDING_URL is required when AGB_EMBEDDING_API_KEY is set"))
		}
		if cfg.Embedding.Model == "" {
			errs = append(errs, errors.New("AGB_EMBEDDING_MODEL is required when AGB_EMBEDDING_API_KEY is set"))
		}
	}
	if strings.ContainsAny(cfg.ContextEngine.VoyageAPIKey, "\r\n\x00") {
		errs = append(errs, errors.New("AGB_VOYAGE_API_KEY must not contain control characters"))
	}
	if cfg.ContextEngine.VoyageBaseURL != "" {
		if err := validateHTTPBaseURL("AGB_VOYAGE_BASE_URL", cfg.ContextEngine.VoyageBaseURL); err != nil {
			errs = append(errs, err)
		}
	}
	if strings.ContainsAny(cfg.ContextEngine.OpenRouterAPIKey, "\r\n\x00") {
		errs = append(errs, errors.New("AGB_OPENROUTER_API_KEY must not contain control characters"))
	}
	if cfg.ContextEngine.OpenRouterBaseURL != "" {
		if err := validateHTTPBaseURL("AGB_OPENROUTER_BASE_URL", cfg.ContextEngine.OpenRouterBaseURL); err != nil {
			errs = append(errs, err)
		}
	}
	for _, d := range []struct {
		env string
		dst *time.Duration
	}{
		{"AGB_EMBED_QUERY_TIMEOUT", &cfg.ContextEngine.EmbedQueryTimeout},
		{"AGB_EMBED_INDEX_TIMEOUT", &cfg.ContextEngine.EmbedIndexTimeout},
		{"AGB_EMBED_AUTH_COOLDOWN", &cfg.ContextEngine.EmbedAuthCooldown},
		{"AGB_EMBED_SOFT_COOLDOWN", &cfg.ContextEngine.EmbedSoftCooldown},
	} {
		if v := strings.TrimSpace(getenv(d.env)); v != "" {
			dur, err := time.ParseDuration(v)
			if err != nil || dur <= 0 {
				errs = append(errs, fmt.Errorf("%s must be a positive duration, got %q", d.env, previewValue(v)))
			} else {
				*d.dst = dur
			}
		}
	}
	for _, n := range []struct {
		env      string
		dst      *int
		min, max int
	}{
		{"AGB_CONTEXT_CHANNEL_LIMIT", &cfg.ContextEngine.ChannelLimit, 1, 500},
		{"AGB_CONTEXT_POOL_LIMIT", &cfg.ContextEngine.PoolLimit, 1, 100},
		{"AGB_CONTEXT_EXPAND_TOP", &cfg.ContextEngine.ExpandTop, 0, 25},
		{"AGB_CONTEXT_EXPAND_MAX", &cfg.ContextEngine.ExpandMax, 1, 50},
	} {
		if v := strings.TrimSpace(getenv(n.env)); v != "" {
			i, err := strconv.Atoi(v)
			if err != nil || i < n.min || i > n.max {
				errs = append(errs, fmt.Errorf("%s must be an integer between %d and %d, got %q", n.env, n.min, n.max, previewValue(v)))
			} else {
				*n.dst = i
			}
		}
	}
	if v := strings.TrimSpace(getenv("AGB_INDEX_HEADER_TAGS")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("AGB_INDEX_HEADER_TAGS must be true or false, got %q", previewValue(v)))
		} else {
			cfg.ContextEngine.IndexHeaderTags = b
		}
	}
	if v := strings.TrimSpace(getenv("AGB_CONTEXT_CONFIDENCE_CUTOFF")); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || f > 1 || f != f {
			errs = append(errs, fmt.Errorf("AGB_CONTEXT_CONFIDENCE_CUTOFF must be a number between 0 and 1, got %q", previewValue(v)))
		} else {
			cfg.ContextEngine.ContextConfidenceCutoff = f
		}
	}
	if v := strings.TrimSpace(getenv("AGB_RERANK_TIMEOUT")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("AGB_RERANK_TIMEOUT must be a positive duration, got %q", previewValue(v)))
		} else {
			cfg.ContextEngine.RerankTimeout = d
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return cfg, nil
}

// parseActors parses "id:kind,id:kind".
func parseActors(v string) ([]model.Actor, error) {
	if strings.TrimSpace(v) == "" {
		return nil, errors.New("AGB_ACTORS is required (example: owner:user,claude:agent)")
	}
	var out []model.Actor
	seen := map[string]bool{}
	for _, item := range strings.Split(v, ",") {
		item = strings.TrimSpace(item)
		id, kind, ok := strings.Cut(item, ":")
		if !ok {
			return nil, fmt.Errorf("AGB_ACTORS entry %q must be id:kind", previewValue(item))
		}
		if !model.ValidActorID(id) {
			return nil, fmt.Errorf("AGB_ACTORS actor id %q must match ^[a-z0-9]{1,32}$", previewValue(id))
		}
		k, ok := model.ParseActorKind(kind)
		if !ok {
			return nil, fmt.Errorf("AGB_ACTORS actor kind %q must be user or agent", previewValue(kind))
		}
		if seen[id] {
			return nil, fmt.Errorf("AGB_ACTORS actor %q declared twice", id)
		}
		seen[id] = true
		out = append(out, model.Actor{ID: id, Kind: k})
	}
	return out, nil
}

const maxErrValueRunes = 120

// previewValue caps an invalid environment value echoed in an error message at
// maxErrValueRunes runes on a UTF-8 boundary so a large broken value does not
// produce an unbounded error string.
func previewValue(s string) string {
	n := 0
	for i := range s {
		if n == maxErrValueRunes {
			return strings.ToValidUTF8(s[:i], "�") + "...(truncated)"
		}
		n++
	}
	return strings.ToValidUTF8(s, "�")
}

// validateDatabaseURL checks that raw uses the postgres:// or postgresql://
// scheme with a host. Error messages never echo raw values or credentials.
func validateDatabaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("AGB_DATABASE_URL must be a valid postgres:// or postgresql:// URL")
	}
	switch strings.ToLower(u.Scheme) {
	case "postgres", "postgresql":
	default:
		return errors.New("AGB_DATABASE_URL must use the postgres:// or postgresql:// scheme")
	}
	if u.Host == "" && u.Query().Get("host") == "" {
		return errors.New("AGB_DATABASE_URL must include a database host")
	}
	return nil
}

// validateHTTPBaseURL checks that raw is a valid http:// or https:// base URL
// without userinfo, query parameters, or fragments. Error messages never echo
// raw values or credentials.
func validateHTTPBaseURL(envName, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s must be a valid http:// or https:// URL", envName)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return fmt.Errorf("%s must use the http:// or https:// scheme", envName)
	}
	if u.Host == "" {
		return fmt.Errorf("%s must include a host", envName)
	}
	if u.User != nil {
		return fmt.Errorf("%s must not contain userinfo", envName)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return fmt.Errorf("%s must not contain query parameters or fragments", envName)
	}
	return nil
}

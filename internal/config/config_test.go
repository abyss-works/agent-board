package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/wsk0715/agent-board/internal/model"
)

const testToken = "test-token-0123456789abcdef0123456789" // 38 chars, dummy

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"AGB_TOKEN":  testToken,
		"AGB_ACTORS": "owner:user,claude:agent",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:8420" {
		t.Errorf("Addr = %q", cfg.Addr)
	}
	if cfg.DataDir != "./data" {
		t.Errorf("DataDir = %q", cfg.DataDir)
	}
	if cfg.Token != testToken {
		t.Errorf("Token not kept")
	}
	if len(cfg.Actors) != 2 || cfg.Actors[0].ID != "owner" || cfg.Actors[0].Kind != "user" || cfg.Actors[1].ID != "claude" || cfg.Actors[1].Kind != "agent" {
		t.Errorf("Actors = %+v", cfg.Actors)
	}
	if cfg.WebDir != "" {
		t.Errorf("WebDir = %q, want empty (web client not served)", cfg.WebDir)
	}
	if cfg.Backup.Enabled() {
		t.Error("backup must be disabled without a bucket")
	}
	if cfg.Backup.Interval != time.Hour || cfg.Backup.Retention != 672*time.Hour || cfg.Backup.Prefix != "agb" {
		t.Errorf("Backup defaults = %+v", cfg.Backup)
	}
}

func TestLoadOverrides(t *testing.T) {
	webDir := t.TempDir()
	cfg, err := Load(env(map[string]string{
		"AGB_TOKEN":                    testToken,
		"AGB_ACTORS":                   "owner:user",
		"AGB_ADDR":                     "100.64.0.1:9000",
		"AGB_DATA_DIR":                 "/data",
		"AGB_WEB_DIR":                  webDir,
		"AGB_BACKUP_BUCKET":            "agb-backup",
		"AGB_BACKUP_ENDPOINT":          "https://example.r2.cloudflarestorage.com",
		"AGB_BACKUP_ACCESS_KEY_ID":     "dummy-id",
		"AGB_BACKUP_SECRET_ACCESS_KEY": "dummy-secret",
		"AGB_BACKUP_PREFIX":            "p",
		"AGB_BACKUP_INTERVAL":          "30m",
		"AGB_BACKUP_RETENTION":         "48h",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "100.64.0.1:9000" || cfg.DataDir != "/data" || cfg.WebDir != webDir {
		t.Errorf("overrides = %+v", cfg)
	}
	if !cfg.Backup.Enabled() || cfg.Backup.Interval != 30*time.Minute || cfg.Backup.Retention != 48*time.Hour || cfg.Backup.Prefix != "p" {
		t.Errorf("Backup = %+v", cfg.Backup)
	}
}

func TestLoadZeroConfigDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatalf("empty env Load: %v", err)
	}
	if cfg.Token != "" {
		t.Errorf("Token = %q, want empty", cfg.Token)
	}
	if cfg.LocalMode {
		t.Error("LocalMode = true, want false")
	}
	wantActors := DefaultActors()
	if !reflect.DeepEqual(cfg.Actors, wantActors) {
		t.Errorf("Actors = %+v, want %+v", cfg.Actors, wantActors)
	}

	// Whitespace-only AGB_ACTORS falls back to DefaultActors.
	cfgWS, err := Load(env(map[string]string{"AGB_ACTORS": "  \t\n "}))
	if err != nil {
		t.Fatalf("whitespace AGB_ACTORS Load: %v", err)
	}
	if !reflect.DeepEqual(cfgWS.Actors, wantActors) {
		t.Errorf("whitespace Actors = %+v, want %+v", cfgWS.Actors, wantActors)
	}

	// DefaultActors returns a fresh slice so mutating it cannot poison later calls.
	copy1 := DefaultActors()
	if len(copy1) != 5 ||
		copy1[0] != (model.Actor{ID: "owner", Kind: model.ActorUser}) ||
		copy1[1] != (model.Actor{ID: "claude", Kind: model.ActorAgent}) ||
		copy1[2] != (model.Actor{ID: "codex", Kind: model.ActorAgent}) ||
		copy1[3] != (model.Actor{ID: "gemini", Kind: model.ActorAgent}) ||
		copy1[4] != (model.Actor{ID: "system", Kind: model.ActorUser}) {
		t.Fatalf("unexpected DefaultActors: %+v", copy1)
	}
	copy1[0].ID = "mutated"
	copy2 := DefaultActors()
	if copy2[0].ID != "owner" {
		t.Errorf("DefaultActors was mutated through caller slice: %+v", copy2)
	}

	// Exact MinTokenLength boundary is accepted; MinTokenLength-1 is rejected.
	if cfg32, err := Load(env(map[string]string{"AGB_TOKEN": strings.Repeat("a", MinTokenLength)})); err != nil || len(cfg32.Token) != MinTokenLength {
		t.Errorf("32-char token: cfg=%+v err=%v", cfg32, err)
	}
	if _, err := Load(env(map[string]string{"AGB_TOKEN": strings.Repeat("a", MinTokenLength-1)})); err == nil || !strings.Contains(err.Error(), "32") {
		t.Errorf("31-char token: err=%v, want length error", err)
	}

	// LoadLocal sets LocalMode = true.
	localCfg, err := LoadLocal(env(nil), LocalOptions{DataDir: filepath.Join(t.TempDir(), "local")})
	if err != nil {
		t.Fatalf("LoadLocal: %v", err)
	}
	if !localCfg.LocalMode {
		t.Error("LoadLocal LocalMode = false, want true")
	}
}

func TestLoadRejects(t *testing.T) {
	base := map[string]string{"AGB_TOKEN": testToken, "AGB_ACTORS": "owner:user"}
	cases := []struct {
		name string
		set  map[string]string
		want string
	}{
		{"short token", map[string]string{"AGB_TOKEN": "short"}, "32"},
		{"bad actor format", map[string]string{"AGB_ACTORS": "owner"}, "AGB_ACTORS"},
		{"bad actor id", map[string]string{"AGB_ACTORS": "Owner:user"}, "Owner"},
		{"bad actor kind", map[string]string{"AGB_ACTORS": "owner:bot"}, "bot"},
		{"duplicate actor", map[string]string{"AGB_ACTORS": "owner:user,owner:agent"}, "owner"},
		{"bad interval", map[string]string{"AGB_BACKUP_INTERVAL": "soon"}, "AGB_BACKUP_INTERVAL"},
		{"zero interval", map[string]string{"AGB_BACKUP_INTERVAL": "0s"}, "AGB_BACKUP_INTERVAL"},
		{"bad retention", map[string]string{"AGB_BACKUP_RETENTION": "-1h"}, "AGB_BACKUP_RETENTION"},
		{"bucket without endpoint", map[string]string{"AGB_BACKUP_BUCKET": "b"}, "AGB_BACKUP_ENDPOINT"},
	}
	for _, c := range cases {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range c.set {
			m[k] = v
		}
		_, err := Load(env(m))
		if err == nil {
			t.Errorf("%s: expected error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not mention %q", c.name, err, c.want)
		}
		if strings.Contains(err.Error(), testToken) {
			t.Errorf("%s: error leaks the token", c.name)
		}
	}
}

func TestLoadRejectsUnusableWebDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "index.html")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"missing folder": filepath.Join(t.TempDir(), "none"),
		"regular file":   file,
	}
	for name, dir := range cases {
		_, err := Load(env(map[string]string{"AGB_TOKEN": testToken, "AGB_ACTORS": "owner:user", "AGB_WEB_DIR": dir}))
		if err == nil || !strings.Contains(err.Error(), "AGB_WEB_DIR") {
			t.Errorf("%s: err = %v, want an AGB_WEB_DIR error", name, err)
		}
	}
}

func TestLoadEmbedding(t *testing.T) {
	base := map[string]string{"AGB_TOKEN": testToken, "AGB_ACTORS": "owner:user"}
	with := func(kv ...string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return env(m)
	}

	cfg, err := Load(with())
	if err != nil {
		t.Fatalf("without a key: %v", err)
	}
	if cfg.Embedding.Enabled() || cfg.Embedding.Interval != time.Minute || cfg.Embedding.QueryTimeout != 10*time.Second {
		t.Errorf("without a key: %+v", cfg.Embedding)
	}

	cfg, err = Load(with("AGB_EMBEDDING_API_KEY", "k", "AGB_EMBEDDING_URL", "https://example.test/v1/embeddings", "AGB_EMBEDDING_MODEL", "m",
		"AGB_EMBEDDING_QUERY_PREFIX", `Instruct: x\nQuery: `, "AGB_EMBEDDING_INTERVAL", "5m", "AGB_EMBEDDING_QUERY_TIMEOUT", "20s"))
	if err != nil {
		t.Fatal(err)
	}
	e := cfg.Embedding
	if e.Provider != nil {
		t.Errorf("Provider = %s, want nil when unset", e.Provider)
	}
	if !e.Enabled() || e.APIKey != "k" || e.URL != "https://example.test/v1/embeddings" || e.Model != "m" || e.QueryPrefix != "Instruct: x\nQuery: " || e.Interval != 5*time.Minute || e.QueryTimeout != 20*time.Second {
		t.Errorf("Embedding = %+v", e)
	}

	for name, tc := range map[string]struct {
		value string
		want  string // the Provider kept, compared after compacting
	}{
		"object":                  {`{"order":["x"]}`, `{"order":["x"]}`},
		"empty object":            {`{}`, `{}`},
		"object with outer space": {`  {"order":["a"]}  `, `{"order":["a"]}`},
	} {
		cfg, err := Load(with("AGB_EMBEDDING_PROVIDER", tc.value))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got bytes.Buffer
		if err := json.Compact(&got, cfg.Embedding.Provider); err != nil || got.String() != tc.want {
			t.Errorf("%s: Provider = %s (%v), want %s", name, cfg.Embedding.Provider, err, tc.want)
		}
	}

	for name, tc := range map[string]struct {
		kv   []string
		want string
	}{
		"url":                    {[]string{"AGB_EMBEDDING_API_KEY", "secret-key", "AGB_EMBEDDING_MODEL", "m"}, "AGB_EMBEDDING_URL"},
		"model":                  {[]string{"AGB_EMBEDDING_API_KEY", "secret-key", "AGB_EMBEDDING_URL", "https://example.test"}, "AGB_EMBEDDING_MODEL"},
		"interval":               {[]string{"AGB_EMBEDDING_INTERVAL", "soon"}, "AGB_EMBEDDING_INTERVAL"},
		"query timeout":          {[]string{"AGB_EMBEDDING_QUERY_TIMEOUT", "soon"}, "AGB_EMBEDDING_QUERY_TIMEOUT"},
		"query timeout zero":     {[]string{"AGB_EMBEDDING_QUERY_TIMEOUT", "0s"}, "AGB_EMBEDDING_QUERY_TIMEOUT"},
		"provider broken":        {[]string{"AGB_EMBEDDING_PROVIDER", `{"order":`}, "AGB_EMBEDDING_PROVIDER"},
		"provider array":         {[]string{"AGB_EMBEDDING_PROVIDER", `["x"]`}, "AGB_EMBEDDING_PROVIDER"},
		"provider string":        {[]string{"AGB_EMBEDDING_PROVIDER", `"x"`}, "AGB_EMBEDDING_PROVIDER"},
		"provider number":        {[]string{"AGB_EMBEDDING_PROVIDER", `1`}, "AGB_EMBEDDING_PROVIDER"},
		"provider null":          {[]string{"AGB_EMBEDDING_PROVIDER", `null`}, "AGB_EMBEDDING_PROVIDER"},
		"provider blank":         {[]string{"AGB_EMBEDDING_PROVIDER", "   "}, "AGB_EMBEDDING_PROVIDER"},
		"provider trailing text": {[]string{"AGB_EMBEDDING_PROVIDER", `{"order":["a"]} trailing`}, "AGB_EMBEDDING_PROVIDER"},
		"provider 10KB broken":   {[]string{"AGB_EMBEDDING_PROVIDER", "{" + strings.Repeat("a", 10<<10)}, "AGB_EMBEDDING_PROVIDER"},
	} {
		_, err := Load(with(tc.kv...))
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret-key") {
			t.Errorf("%s: err = %v, want it to name %s and not the key", name, err, tc.want)
		}
	}
}

func TestLoadTruncatesLongInvalidValues(t *testing.T) {
	base := map[string]string{"AGB_TOKEN": testToken, "AGB_ACTORS": "owner:user"}
	with := func(k, v string) func(string) string {
		m := map[string]string{}
		for bk, bv := range base {
			m[bk] = bv
		}
		m[k] = v
		return env(m)
	}

	// Short values are echoed whole, without a truncation marker.
	short := "not-json-" + strings.Repeat("x", 41) // 50 runes
	_, err := Load(with("AGB_EMBEDDING_PROVIDER", short))
	if err == nil {
		t.Fatal("expected error for short invalid provider")
	}
	if !strings.Contains(err.Error(), short) || strings.Contains(err.Error(), "...(truncated)") {
		t.Errorf("50-rune value: err = %q, want %q verbatim without truncation", err.Error(), short)
	}

	// At 120 runes, still verbatim without truncation.
	exact := "{" + strings.Repeat("a", 119)
	_, err = Load(with("AGB_EMBEDDING_PROVIDER", exact))
	if err == nil {
		t.Fatal("expected error for 120-rune invalid provider")
	}
	if !strings.Contains(err.Error(), exact) || strings.Contains(err.Error(), "...(truncated)") {
		t.Errorf("120-rune value: err = %q, want %q verbatim without truncation", err.Error(), exact)
	}

	// 201-rune ASCII value: first 120 runes + "...(truncated)", under 300 bytes.
	long200 := "{" + strings.Repeat("a", 200)
	_, err = Load(with("AGB_EMBEDDING_PROVIDER", long200))
	if err == nil {
		t.Fatal("expected error for 201-rune invalid provider")
	}
	msg := err.Error()
	wantPrefix := "{" + strings.Repeat("a", 119)
	if !strings.Contains(msg, wantPrefix+"...(truncated)") || strings.Contains(msg, strings.Repeat("a", 120)) || len(msg) >= 300 {
		t.Errorf("201-rune value: len=%d err = %q", len(msg), msg)
	}

	// 10KB broken value and multibyte Hangul across the 120-rune boundary stay valid UTF-8 and bounded.
	for name, kv := range map[string][2]string{
		"provider 10KB":       {"AGB_EMBEDDING_PROVIDER", "{" + strings.Repeat("a", 10<<10)},
		"provider hangul":     {"AGB_EMBEDDING_PROVIDER", "{" + strings.Repeat("가", 200)},
		"backup interval":     {"AGB_BACKUP_INTERVAL", strings.Repeat("나", 200)},
		"backup retention":    {"AGB_BACKUP_RETENTION", strings.Repeat("다", 200)},
		"embed interval":      {"AGB_EMBEDDING_INTERVAL", strings.Repeat("라", 200)},
		"embed query timeout": {"AGB_EMBEDDING_QUERY_TIMEOUT", strings.Repeat("사", 200)},
		"web dir":             {"AGB_WEB_DIR", filepath.Join(t.TempDir(), strings.Repeat("마", 200))},
		"actors entry":        {"AGB_ACTORS", strings.Repeat("a", 200)},
		"actors id":           {"AGB_ACTORS", strings.Repeat("A", 200) + ":user"},
		"actors kind":         {"AGB_ACTORS", "owner:" + strings.Repeat("b", 200)},
	} {
		_, err := Load(with(kv[0], kv[1]))
		if err == nil {
			t.Errorf("%s: expected error", name)
			continue
		}
		got := err.Error()
		if !utf8.ValidString(got) {
			t.Errorf("%s: error is not valid UTF-8: %q", name, got)
		}
		if !strings.Contains(got, "...(truncated)") {
			t.Errorf("%s: error missing ...(truncated): %q", name, got)
		}
		if len(got) > 600 {
			t.Errorf("%s: error too long (%d bytes): %q", name, len(got), got[:200])
		}
	}
}

func TestLoadDatabaseConfig(t *testing.T) {
	base := map[string]string{"AGB_TOKEN": testToken, "AGB_ACTORS": "owner:user"}
	with := func(kv ...string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return env(m)
	}

	// Default SQLite mode when AGB_DATABASE_URL is empty.
	cfg, err := Load(with())
	if err != nil {
		t.Fatalf("default: %v", err)
	}
	if cfg.UsePostgres() || cfg.DatabaseURL != "" || cfg.DBMaxConns != DefaultDBMaxConns {
		t.Errorf("default db config = %+v", cfg)
	}

	// Valid postgres:// and postgresql:// URLs and custom max conns.
	for _, u := range []string{
		"postgres://agb:secret@127.0.0.1:5432/agb?sslmode=disable",
		"postgresql://agb:secret@localhost:5432/agb",
		"postgres:///agb?host=/var/run/postgresql",
	} {
		cfg, err := Load(with("AGB_DATABASE_URL", u, "AGB_DB_MAX_CONNS", "32"))
		if err != nil {
			t.Fatalf("valid url %q: %v", u, err)
		}
		if !cfg.UsePostgres() || cfg.DatabaseURL != u || cfg.DBMaxConns != 32 {
			t.Errorf("cfg = %+v", cfg)
		}
	}

	// Invalid URLs must reject and NEVER leak credentials or userinfo.
	const secretPass = "super-secret-pg-pass-9876"
	for name, badURL := range map[string]string{
		"wrong scheme":  "mysql://admin:" + secretPass + "@127.0.0.1:3306/agb",
		"http scheme":   "http://admin:" + secretPass + "@127.0.0.1:8080/agb",
		"missing host":  "postgres://admin:" + secretPass + "@/agb",
		"malformed url": "postgres://admin:" + secretPass + "@127.0.0.1:badport/agb",
		"bare text":     "admin:" + secretPass + "@localhost",
	} {
		_, err := Load(with("AGB_DATABASE_URL", badURL))
		if err == nil {
			t.Errorf("%s: expected error", name)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, "AGB_DATABASE_URL") {
			t.Errorf("%s: error %q does not name AGB_DATABASE_URL", name, msg)
		}
		if strings.Contains(msg, secretPass) || strings.Contains(msg, "admin:") {
			t.Errorf("%s: error leaked credentials: %q", name, msg)
		}
	}

	// Upper bound accepted at MaxDBMaxConns.
	if cfg, err := Load(with("AGB_DB_MAX_CONNS", "1000")); err != nil || cfg.DBMaxConns != 1000 {
		t.Errorf("AGB_DB_MAX_CONNS=1000: cfg=%+v err=%v", cfg, err)
	}

	// Invalid AGB_DB_MAX_CONNS values including int32 overflow and > MaxDBMaxConns.
	for _, bad := range []string{"0", "-4", "abc", "1001", "2147483648"} {
		_, err := Load(with("AGB_DB_MAX_CONNS", bad))
		if err == nil || !strings.Contains(err.Error(), "AGB_DB_MAX_CONNS") {
			t.Errorf("AGB_DB_MAX_CONNS=%q: err = %v, want AGB_DB_MAX_CONNS error", bad, err)
		}
	}
}

func TestLoadContextEngineConfig(t *testing.T) {
	base := map[string]string{"AGB_TOKEN": testToken, "AGB_ACTORS": "owner:user"}
	with := func(kv ...string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return env(m)
	}

	// Defaults without Voyage credentials.
	cfg, err := Load(with())
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if cfg.ContextEngine.VoyageEnabled() ||
		cfg.ContextEngine.ContextConfidenceCutoff != DefaultContextConfidenceCutoff ||
		cfg.ContextEngine.RerankTimeout != DefaultRerankTimeout {
		t.Fatalf("unexpected defaults: %+v", cfg.ContextEngine)
	}

	// Valid overrides.
	cfg, err = Load(with(
		"AGB_VOYAGE_API_KEY", "  test-voyage-key-value  ",
		"AGB_VOYAGE_BASE_URL", "https://api.voyageai.com/v1",
		"AGB_VOYAGE_EMBED_MODEL", "voyage-4",
		"AGB_VOYAGE_RERANK_MODEL", "rerank-3-lite",
		"AGB_CONTEXT_CONFIDENCE_CUTOFF", "0.25",
		"AGB_RERANK_TIMEOUT", "2s",
	))
	if err != nil {
		t.Fatalf("overrides: %v", err)
	}
	ce := cfg.ContextEngine
	if !ce.VoyageEnabled() || ce.VoyageAPIKey != "test-voyage-key-value" ||
		ce.VoyageBaseURL != "https://api.voyageai.com/v1" ||
		ce.VoyageEmbedModel != "voyage-4" ||
		ce.VoyageRerankModel != "rerank-3-lite" ||
		ce.ContextConfidenceCutoff != 0.25 ||
		ce.RerankTimeout != 2*time.Second {
		t.Fatalf("unexpected overrides: %+v", ce)
	}

	// Control characters in API key and bad URLs must fail without leaking secrets.
	const secretKey = "pa-ultra-secret-key-999"
	_, err = Load(with("AGB_VOYAGE_API_KEY", secretKey+"\ninjected"))
	if err == nil || !strings.Contains(err.Error(), "AGB_VOYAGE_API_KEY") || strings.Contains(err.Error(), secretKey) {
		t.Fatalf("control-char key err = %v, want AGB_VOYAGE_API_KEY without leaking secret", err)
	}

	for name, badURL := range map[string]string{
		"ftp scheme":  "ftp://example.com/v1",
		"userinfo":    "https://user:" + secretKey + "@example.com/v1",
		"query param": "https://example.com/v1?key=" + secretKey,
		"missinghost": "https:///v1",
	} {
		_, err := Load(with("AGB_VOYAGE_BASE_URL", badURL))
		if err == nil || !strings.Contains(err.Error(), "AGB_VOYAGE_BASE_URL") || strings.Contains(err.Error(), secretKey) {
			t.Errorf("%s: err = %v, want AGB_VOYAGE_BASE_URL without leaking secret", name, err)
		}
	}

	for _, bad := range []string{"-0.1", "1.5", "NaN", "abc"} {
		if _, err := Load(with("AGB_CONTEXT_CONFIDENCE_CUTOFF", bad)); err == nil || !strings.Contains(err.Error(), "AGB_CONTEXT_CONFIDENCE_CUTOFF") {
			t.Errorf("cutoff %q: err = %v", bad, err)
		}
	}
	for _, bad := range []string{"0s", "-100ms", "soon"} {
		if _, err := Load(with("AGB_RERANK_TIMEOUT", bad)); err == nil || !strings.Contains(err.Error(), "AGB_RERANK_TIMEOUT") {
			t.Errorf("rerank timeout %q: err = %v", bad, err)
		}
	}
}

func TestLoadOpenRouterFallbackConfig(t *testing.T) {
	base := map[string]string{"AGB_TOKEN": testToken, "AGB_ACTORS": "owner:user"}
	with := func(kv ...string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return env(m)
	}

	cfg, err := Load(with())
	if err != nil || cfg.ContextEngine.SemanticEnabled() {
		t.Fatalf("no keys: semantic must be off, err=%v", err)
	}

	cfg, err = Load(with("AGB_OPENROUTER_API_KEY", "  or-test-key-value  "))
	if err != nil {
		t.Fatal(err)
	}
	ce := cfg.ContextEngine
	if ce.VoyageEnabled() || !ce.OpenRouterEnabled() || !ce.SemanticEnabled() || ce.OpenRouterAPIKey != "or-test-key-value" {
		t.Fatalf("openrouter only: %+v", ce)
	}

	cfg, err = Load(with(
		"AGB_OPENROUTER_BASE_URL", "https://openrouter.ai/api/v1",
		"AGB_OPENROUTER_EMBED_MODEL", "mongodb/voyage-4",
		"AGB_OPENROUTER_RERANK_MODEL", "mongodb/rerank-3-lite",
		"AGB_EMBED_QUERY_TIMEOUT", "700ms",
		"AGB_EMBED_INDEX_TIMEOUT", "12s",
		"AGB_EMBED_AUTH_COOLDOWN", "5m",
		"AGB_EMBED_SOFT_COOLDOWN", "20s",
	))
	if err != nil {
		t.Fatal(err)
	}
	ce = cfg.ContextEngine
	if ce.EmbedQueryTimeout != 700*time.Millisecond || ce.EmbedIndexTimeout != 12*time.Second ||
		ce.EmbedAuthCooldown != 5*time.Minute || ce.EmbedSoftCooldown != 20*time.Second ||
		ce.OpenRouterEmbedModel != "mongodb/voyage-4" {
		t.Fatalf("overrides: %+v", ce)
	}

	const secretKey = "or-ultra-secret-key-999"
	if _, err := Load(with("AGB_OPENROUTER_API_KEY", secretKey+"\ninjected")); err == nil ||
		!strings.Contains(err.Error(), "AGB_OPENROUTER_API_KEY") || strings.Contains(err.Error(), secretKey) {
		t.Fatalf("control-char key err = %v", err)
	}
	for name, badURL := range map[string]string{
		"ftp scheme": "ftp://example.com/v1",
		"userinfo":   "https://user:" + secretKey + "@example.com/v1",
	} {
		if _, err := Load(with("AGB_OPENROUTER_BASE_URL", badURL)); err == nil ||
			!strings.Contains(err.Error(), "AGB_OPENROUTER_BASE_URL") || strings.Contains(err.Error(), secretKey) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for _, name := range []string{"AGB_EMBED_QUERY_TIMEOUT", "AGB_EMBED_INDEX_TIMEOUT", "AGB_EMBED_AUTH_COOLDOWN", "AGB_EMBED_SOFT_COOLDOWN"} {
		for _, bad := range []string{"0s", "-1s", "soon"} {
			if _, err := Load(with(name, bad)); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%q: err = %v", name, bad, err)
			}
		}
	}
}

func TestLoadRetrievalTuningConfig(t *testing.T) {
	base := map[string]string{"AGB_TOKEN": testToken, "AGB_ACTORS": "owner:user"}
	with := func(kv ...string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return env(m)
	}
	cfg, err := Load(with())
	ce := cfg.ContextEngine
	if err != nil || ce.ChannelLimit != 0 || ce.PoolLimit != 0 || ce.ExpandTop != 0 || ce.ExpandMax != 0 || ce.IndexHeaderTags {
		t.Fatalf("defaults must stay off: %+v err=%v", ce, err)
	}
	cfg, err = Load(with("AGB_CONTEXT_CHANNEL_LIMIT", "100", "AGB_CONTEXT_POOL_LIMIT", "50", "AGB_CONTEXT_EXPAND_TOP", "5", "AGB_CONTEXT_EXPAND_MAX", "12", "AGB_INDEX_HEADER_TAGS", "true"))
	ce = cfg.ContextEngine
	if err != nil || ce.ChannelLimit != 100 || ce.PoolLimit != 50 || ce.ExpandTop != 5 || ce.ExpandMax != 12 || !ce.IndexHeaderTags {
		t.Fatalf("overrides: %+v err=%v", ce, err)
	}
	for _, c := range []struct{ name, val string }{
		{"AGB_CONTEXT_CHANNEL_LIMIT", "0"}, {"AGB_CONTEXT_CHANNEL_LIMIT", "501"}, {"AGB_CONTEXT_POOL_LIMIT", "-1"},
		{"AGB_CONTEXT_POOL_LIMIT", "x"}, {"AGB_CONTEXT_EXPAND_TOP", "26"}, {"AGB_CONTEXT_EXPAND_MAX", "0"}, {"AGB_INDEX_HEADER_TAGS", "maybe"},
	} {
		if _, err := Load(with(c.name, c.val)); err == nil || !strings.Contains(err.Error(), c.name) {
			t.Errorf("%s=%q: err = %v", c.name, c.val, err)
		}
	}
}

func TestLoadAuthModeConfig(t *testing.T) {
	// Unset or whitespace-only defaults to required.
	for name, raw := range map[string]string{
		"unset":      "",
		"whitespace": "  \t\n ",
		"explicit":   "required",
		"mixed case": "  ReQuIrEd  ",
	} {
		m := map[string]string{}
		if name != "unset" {
			m["AGB_AUTH_MODE"] = raw
		}
		cfg, err := Load(env(m))
		if err != nil {
			t.Fatalf("%s: Load error: %v", name, err)
		}
		if cfg.AuthMode != AuthModeRequired {
			t.Errorf("%s: AuthMode = %q, want %q", name, cfg.AuthMode, AuthModeRequired)
		}
	}

	// "none" is accepted case-insensitively with surrounding whitespace.
	for _, raw := range []string{"none", "NONE", "  None\t"} {
		cfg, err := Load(env(map[string]string{"AGB_AUTH_MODE": raw}))
		if err != nil {
			t.Fatalf("AGB_AUTH_MODE=%q: %v", raw, err)
		}
		if cfg.AuthMode != AuthModeNone {
			t.Errorf("AGB_AUTH_MODE=%q: AuthMode = %q, want %q", raw, cfg.AuthMode, AuthModeNone)
		}
	}

	// Invalid values are rejected with an AGB_AUTH_MODE error.
	for _, bad := range []string{"off", "disabled", "optional", "true", strings.Repeat("x", 200)} {
		_, err := Load(env(map[string]string{"AGB_AUTH_MODE": bad}))
		if err == nil || !strings.Contains(err.Error(), "AGB_AUTH_MODE") {
			t.Errorf("AGB_AUTH_MODE=%q: err = %v, want AGB_AUTH_MODE error", bad, err)
		}
	}

	// LoadLocal preserves LocalMode=true and respects default/explicit AGB_AUTH_MODE.
	localDefault, err := LoadLocal(env(nil), LocalOptions{DataDir: filepath.Join(t.TempDir(), "local-default")})
	if err != nil {
		t.Fatalf("LoadLocal default: %v", err)
	}
	if !localDefault.LocalMode || localDefault.AuthMode != AuthModeRequired {
		t.Errorf("LoadLocal default: LocalMode=%v AuthMode=%q, want true %q", localDefault.LocalMode, localDefault.AuthMode, AuthModeRequired)
	}
	localNone, err := LoadLocal(env(map[string]string{"AGB_AUTH_MODE": "none"}), LocalOptions{DataDir: filepath.Join(t.TempDir(), "local-none")})
	if err != nil {
		t.Fatalf("LoadLocal none: %v", err)
	}
	if !localNone.LocalMode || localNone.AuthMode != AuthModeNone {
		t.Errorf("LoadLocal none: LocalMode=%v AuthMode=%q, want true %q", localNone.LocalMode, localNone.AuthMode, AuthModeNone)
	}
}

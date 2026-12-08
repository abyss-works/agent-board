package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

var noon = time.Date(2026, 10, 17, 12, 0, 0, 0, time.FixedZone("KST", 9*3600))

func TestResolveSettingsPrecedence(t *testing.T) {
	file := Config{URL: "http://file:1", Token: "file-token", Actor: "owner", SessionID: "file-sess", ClientHost: "file-host"}
	e := env(map[string]string{"AGB_URL": "http://env:2", "AGB_TOKEN": "env-token", "AGB_ACTOR": "codex", "AGB_SESSION_ID": "env-sess", "AGB_CLIENT_HOST": "env-host"})
	g := &globals{url: "http://flag:3", actor: "claude", sessionID: "flag-sess", clientHost: "flag-host"}

	s, err := resolveSettings(g, e, file, noon, "desk")
	if err != nil {
		t.Fatal(err)
	}
	if s.URL != "http://flag:3" || s.Actor != "claude" || s.SessionID != "flag-sess" || s.ClientHost != "flag-host" || s.Token != "env-token" {
		t.Errorf("flags should win (AGB_TOKEN beats file shared token): %+v", s)
	}
	s, err = resolveSettings(&globals{}, e, file, noon, "desk")
	if err != nil {
		t.Fatal(err)
	}
	if s.URL != "http://env:2" || s.Actor != "codex" || s.SessionID != "env-sess" || s.ClientHost != "env-host" || s.Token != "env-token" {
		t.Errorf("env should beat file: %+v", s)
	}
	s, err = resolveSettings(&globals{}, env(nil), file, noon, "desk")
	if err != nil {
		t.Fatal(err)
	}
	if s.URL != "http://file:1" || s.Actor != "owner" || s.SessionID != "file-sess" || s.ClientHost != "file-host" || s.Token != "file-token" {
		t.Errorf("file is the fallback: %+v", s)
	}
}

func TestResolveSettingsDefaults(t *testing.T) {
	file := Config{URL: "http://file:1", Token: "t", Actor: "owner"}
	s, err := resolveSettings(&globals{}, env(nil), file, noon, "DESKTOP_AB C.home.")
	if err != nil {
		t.Fatal(err)
	}
	if s.SessionID != "cli-20261017" {
		t.Errorf("session id = %q, want cli-<local date>", s.SessionID)
	}
	if s.ClientHost != "DESKTOP-AB-C.home" {
		t.Errorf("client host = %q", s.ClientHost)
	}
	if strings.TrimRight(s.URL, "/") != s.URL {
		t.Errorf("url keeps no trailing slash: %q", s.URL)
	}
}

func TestResolveSettingsMissingValues(t *testing.T) {
	// Only URL is required locally; actor defaults to "owner" and token may be empty (AGB_AUTH_MODE=none).
	if _, err := resolveSettings(&globals{}, env(nil), Config{Token: "t", Actor: "owner"}, noon, "desk"); err == nil || !strings.Contains(err.Error(), "AGB_URL") || !strings.Contains(err.Error(), "agb config set") {
		t.Errorf("missing url: err = %v, want mention of AGB_URL and agb config set", err)
	}
	s, err := resolveSettings(&globals{}, env(nil), Config{URL: "http://x"}, noon, "desk")
	if err != nil {
		t.Fatalf("missing actor and token should succeed: %v", err)
	}
	if s.Actor != "owner" || s.Token != "" {
		t.Errorf("got Actor=%q Token=%q, want owner and empty", s.Actor, s.Token)
	}
}

func TestResolveSettingsTokenOrder(t *testing.T) {
	file := Config{
		URL: "http://file:1", Actor: "owner", Token: "shared-file-token",
		Tokens: map[string]string{"codex": "codex-file-token", "claude": "claude-file-token"},
	}
	cases := []struct {
		name string
		g    *globals
		env  map[string]string
		file Config
		want string
	}{
		{"the actor token beats the shared token", &globals{actor: "codex"}, nil, file, "codex-file-token"},
		{"the actor token beats AGB_TOKEN", &globals{actor: "codex"}, map[string]string{"AGB_TOKEN": "env-token"}, file, "codex-file-token"},
		{"AGB_TOKEN beats the shared token when the actor has no token", &globals{actor: "gemini"}, map[string]string{"AGB_TOKEN": "env-token"}, file, "env-token"},
		{"AGB_TOKEN is used when the file has no tokens", &globals{actor: "codex"}, map[string]string{"AGB_TOKEN": "env-token"}, Config{URL: "http://x"}, "env-token"},
		{"actor token from the --actor flag", &globals{actor: "codex"}, nil, file, "codex-file-token"},
		{"actor token from AGB_ACTOR", &globals{}, map[string]string{"AGB_ACTOR": "claude"}, file, "claude-file-token"},
		{"the flag actor picks its own token over the AGB_ACTOR one", &globals{actor: "codex"}, map[string]string{"AGB_ACTOR": "claude"}, file, "codex-file-token"},
		{"actor from the file without its own token uses the shared token", &globals{}, nil, file, "shared-file-token"},
		{"actor without its own token uses the shared token", &globals{actor: "gemini"}, nil, file, "shared-file-token"},
		{"no actor tokens at all uses the shared token", &globals{actor: "codex"}, nil, Config{URL: "http://x", Token: "shared-file-token"}, "shared-file-token"},
		{"AGB_TOKEN beats the shared token in a named context", &globals{context: "prod", actor: "gemini"}, map[string]string{"AGB_TOKEN": "env-token"}, Config{CurrentContext: "prod", Contexts: map[string]ContextConfig{"prod": {URL: "http://prod:1", Token: "prod-shared", Tokens: map[string]string{"claude": "prod-claude"}}}}, "env-token"},
		{"the actor token in a named context beats AGB_TOKEN", &globals{context: "prod", actor: "claude"}, map[string]string{"AGB_TOKEN": "env-token"}, Config{CurrentContext: "prod", Contexts: map[string]ContextConfig{"prod": {URL: "http://prod:1", Token: "prod-shared", Tokens: map[string]string{"claude": "prod-claude"}}}}, "prod-claude"},
		{"owner token in tokens map is shared with other agents", &globals{actor: "worker1"}, nil, Config{URL: "http://x", Tokens: map[string]string{"claude": "claude-file-token", "owner": "owner-file-token"}}, "owner-file-token"},
		{"deterministic first non-empty actor token is shared when owner and shared token are absent", &globals{actor: "worker1"}, nil, Config{URL: "http://x", Tokens: map[string]string{"codex": "codex-file-token", "claude": "claude-file-token", "alpha": ""}}, "claude-file-token"},
		{"no token anywhere returns empty string", &globals{actor: "codex"}, nil, Config{URL: "http://x"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := resolveSettings(tc.g, env(tc.env), tc.file, noon, "desk")
			if err != nil {
				t.Fatal(err)
			}
			if s.Token != tc.want {
				t.Errorf("token = %q, want %q", s.Token, tc.want)
			}
		})
	}
}

func TestResolveSettingsDefaultActorAndUser(t *testing.T) {
	// Default actor is "owner" in every context (default, named remote, local, or flag URL only).
	for name, tc := range map[string]struct {
		g    *globals
		file Config
	}{
		"default context": {&globals{}, Config{URL: "http://remote:8420"}},
		"named remote":    {&globals{context: "prod"}, Config{Contexts: map[string]ContextConfig{"prod": {URL: "https://prod.example.com"}}}},
		"local context":   {&globals{context: "local"}, Config{}},
		"flag url only":   {&globals{url: "http://127.0.0.1:8420"}, Config{}},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := resolveSettings(tc.g, env(nil), tc.file, noon, "desk")
			if err != nil {
				t.Fatalf("resolveSettings: %v", err)
			}
			if s.Actor != "owner" {
				t.Errorf("Actor = %q, want owner", s.Actor)
			}
		})
	}

	// --user beats AGB_USER; omitted leaves User empty.
	base := Config{URL: "http://x"}
	if s, err := resolveSettings(&globals{}, env(nil), base, noon, "desk"); err != nil || s.User != "" {
		t.Errorf("no user: s=%+v err=%v", s, err)
	}
	if s, err := resolveSettings(&globals{}, env(map[string]string{"AGB_USER": "alice"}), base, noon, "desk"); err != nil || s.User != "alice" {
		t.Errorf("AGB_USER: s=%+v err=%v", s, err)
	}
	if s, err := resolveSettings(&globals{user: "bob"}, env(map[string]string{"AGB_USER": "alice"}), base, noon, "desk"); err != nil || s.User != "bob" {
		t.Errorf("--user flag: s=%+v err=%v", s, err)
	}
	if _, err := resolveSettings(&globals{user: "Bad_User"}, env(nil), base, noon, "desk"); err == nil {
		t.Errorf("invalid --user was accepted")
	}
}

func TestResolveSettingsRejectsBadValues(t *testing.T) {
	file := Config{URL: "http://x", Token: "t", Actor: "owner"}
	for name, g := range map[string]*globals{
		"actor":       {actor: "Claude"},
		"session":     {sessionID: "has space"},
		"client host": {clientHost: "-bad-"},
	} {
		if _, err := resolveSettings(g, env(nil), file, noon, "desk"); err == nil {
			t.Errorf("%s: bad value accepted", name)
		}
	}
}

func TestSanitizeHost(t *testing.T) {
	cases := map[string]string{
		"desk":                         "desk",
		"DESKTOP-ABC":                  "DESKTOP-ABC",
		"my host.local":                "my-host.local",
		"_under_score_":                "under-score",
		"...":                          "unknown-host",
		"":                             "unknown-host",
		strings.Repeat("a", 70):        strings.Repeat("a", 63),
		strings.Repeat("a", 63) + ".b": strings.Repeat("a", 63),
	}
	for in, want := range cases {
		if got := sanitizeHost(in); got != want {
			t.Errorf("sanitizeHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConfigFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "agb", "config.json")
	cfg, err := loadConfig(path)
	if err != nil || !reflect.DeepEqual(cfg, Config{}) {
		t.Fatalf("missing file must load as empty: %+v %v", cfg, err)
	}
	want := Config{
		CurrentContext: "default",
		Contexts: map[string]ContextConfig{
			"default": {URL: "http://127.0.0.1:8421", Token: "secret-token-value", Actor: "claude", Tokens: map[string]string{"codex": "agb_codex-token", "claude": "agb_claude-token"}},
		},
	}
	if err := saveConfig(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig(path)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip = %+v %v", got, err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"tokens"`) {
		t.Errorf("actor tokens are saved under tokens: %s", raw)
	}
	if !strings.Contains(string(raw), `"session_id"`) == strings.Contains(string(raw), `"client_host"`) && strings.Contains(string(raw), `"session_id"`) {
		t.Errorf("empty fields should be omitted: %s", raw)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode = %o, want 600", fi.Mode().Perm())
		}
		di, _ := os.Stat(filepath.Dir(path))
		if di.Mode().Perm() != 0o700 {
			t.Errorf("dir mode = %o, want 700", di.Mode().Perm())
		}
	}
}

func TestConfigFileOmitsEmptyTokens(t *testing.T) {
	for name, cfg := range map[string]Config{
		"nil":   {URL: "http://x"},
		"empty": {URL: "http://x", Tokens: map[string]string{}},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := saveConfig(path, cfg); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(path)
		if strings.Contains(string(raw), "tokens") {
			t.Errorf("%s: empty tokens must be omitted: %s", name, raw)
		}
	}
}

func TestConfigFileRejectsGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte("{not json"), 0o600)
	if _, err := loadConfig(path); err == nil {
		t.Error("garbage accepted")
	}
}

func TestDefaultSessionIDUsesLocalDate(t *testing.T) {
	// 2026-10-17 01:00 KST is 2026-10-16 16:00 UTC; the local date wins.
	early := time.Date(2026, 10, 17, 1, 0, 0, 0, time.FixedZone("KST", 9*3600))
	if got := defaultSessionID(early); got != "cli-20261017" {
		t.Errorf("session id = %q", got)
	}
}

func TestLookupHookActor(t *testing.T) {
	cases := []struct {
		name string
		m    map[string]string
		tool string
		want string
	}{
		{"nil map", nil, "claude", ""},
		{"empty map", map[string]string{}, "claude", ""},
		{"blank tool", map[string]string{"claude": "reviewer"}, "  ", ""},
		{"exact match", map[string]string{"claude": "reviewer", "Claude": "other"}, "claude", "reviewer"},
		{"empty exact falls back to fold", map[string]string{"claude": "", "Claude": "reviewer"}, "claude", "reviewer"},
		{"case-insensitive lookup", map[string]string{"Claude": "reviewer"}, "claude", "reviewer"},
		{"uppercase tool lookup", map[string]string{"claude": "reviewer"}, "CLAUDE", "reviewer"},
		{"trimmed tool", map[string]string{"claude": "reviewer"}, " Claude ", "reviewer"},
		{"deterministic sorted fold tie-break", map[string]string{"CLAUDE": "first", "Claude": "second"}, "claude", "first"},
		{"ignores empty values", map[string]string{"claude": "", "CLAUDE": ""}, "claude", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := lookupHookActor(c.m, c.tool); got != c.want {
				t.Errorf("lookupHookActor(%v, %q) = %q, want %q", c.m, c.tool, got, c.want)
			}
		})
	}
}

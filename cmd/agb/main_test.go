package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func run2(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb, func(string) string { return "" })
	return code, out.String(), errb.String()
}

func TestVersion(t *testing.T) {
	code, out, _ := run2("version")
	if code != 0 || !strings.Contains(out, "agb ") {
		t.Fatalf("version: code=%d out=%q", code, out)
	}
}

func TestVersionFlagMatchesVersionCommand(t *testing.T) {
	_, want, _ := run2("version")
	code, out, errb := run2("--version")
	if code != 0 || out != want || errb != "" {
		t.Fatalf("--version: code=%d out=%q err=%q, want out=%q", code, out, errb, want)
	}
}

func TestUsage(t *testing.T) {
	if code, _, errb := run2(); code != 2 || !strings.Contains(errb, "serve") {
		t.Errorf("no args: code=%d err=%q", code, errb)
	}
	if code, _, _ := run2("bogus"); code != 2 {
		t.Errorf("unknown command: code=%d", code)
	}
}

func TestClientCommandsAreDispatched(t *testing.T) {
	if code, out, _ := run2("help"); code != 0 || !strings.Contains(out, "issue") || !strings.Contains(out, "serve") {
		t.Errorf("help: code=%d out=%q", code, out)
	}
	if code, out, _ := run2("issue", "create", "--help"); code != 0 || !strings.Contains(out, "--body-file") {
		t.Errorf("issue create --help: code=%d out=%q", code, out)
	}
	// Without a URL anywhere the client stops before any request.
	var out, errb bytes.Buffer
	code := run([]string{"--config", filepath.Join(t.TempDir(), "none.json"), "health"}, &out, &errb, func(string) string { return "" })
	if code != 2 || !strings.Contains(errb.String(), "AGB_URL") {
		t.Errorf("health without url: code=%d err=%q", code, errb.String())
	}
}

func TestServeInvalidConfigFails(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"serve"}, &out, &errb, func(k string) string {
		if k == "AGB_TOKEN" {
			return "short"
		}
		return ""
	})
	if code != 1 || !strings.Contains(errb.String(), "AGB_TOKEN") {
		t.Errorf("serve with short token: code=%d err=%q", code, errb.String())
	}
}

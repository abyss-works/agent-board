package cli

import (
	"strings"
	"testing"
)

func TestUsageSeparatesCompatSectionAndOmitsMigrateV08(t *testing.T) {
	h := newHarness(t, nil, true)
	if code := h.run("--help"); code != 0 {
		t.Fatalf("--help: code=%d stderr=%s", code, h.stderr)
	}
	out := h.stdout.String()

	const compatHeader = "호환(구형·SQLite):"
	const topicHeader = "주제 (agb help <주제>):"

	compatIdx := strings.Index(out, compatHeader)
	if compatIdx < 0 {
		t.Fatalf("Usage lacks %q:\n%s", compatHeader, out)
	}
	topicIdx := strings.Index(out, topicHeader)
	if topicIdx <= compatIdx {
		t.Fatalf("Usage topic section does not follow compat section:\n%s", out)
	}

	primary := out[:compatIdx]
	compat := out[compatIdx:topicIdx]

	for _, cmd := range []string{
		"context", "ready", "epic", "milestone", "issue", "span", "commit",
		"spec", "record", "edge", "msg", "session", "actor", "watch",
		"agenda", "digest", "board", "activity", "labels", "project",
		"template", "release", "init",
	} {
		if !strings.Contains(primary, "\n  "+cmd+" ") {
			t.Errorf("primary Usage section lacks %q", cmd)
		}
	}

	for _, cmd := range []string{"doc", "search", "find", "recall", "graph", "queue", "topic"} {
		if !strings.Contains(compat, "\n  "+cmd+" ") {
			t.Errorf("compat Usage section lacks %q:\n%s", cmd, compat)
		}
		if strings.Contains(primary, "\n  "+cmd+" ") {
			t.Errorf("primary Usage section still lists compat command %q", cmd)
		}
	}

	if strings.Contains(out, "migrate-v0.8") {
		t.Errorf("Usage must not list migrate-v0.8:\n%s", out)
	}
}

func TestHelpMigrateV08RemainsAvailable(t *testing.T) {
	h := newHarness(t, nil, true)
	if code := h.run("help", "migrate-v0.8"); code != 0 {
		t.Fatalf("help migrate-v0.8: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "agb doc sync") {
		t.Errorf("help migrate-v0.8 output unexpected:\n%s", h.stdout)
	}
}

func TestTopicHelpShowsSQLiteCompatNotice(t *testing.T) {
	if topicCmd.summary != "대주제·주제 관리 (SQLite 호환)" {
		t.Errorf("topicCmd.summary = %q, want %q", topicCmd.summary, "대주제·주제 관리 (SQLite 호환)")
	}
	h := newHarness(t, nil, true)
	if code := h.run("topic", "--help"); code != 0 {
		t.Fatalf("topic --help: code=%d stderr=%s", code, h.stderr)
	}
	out := h.stdout.String()
	for _, want := range []string{"SQLite 호환", "라벨"} {
		if !strings.Contains(out, want) {
			t.Errorf("topic --help lacks %q:\n%s", want, out)
		}
	}
}

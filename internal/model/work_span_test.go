package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidSpanOutcomeAndGitKind(t *testing.T) {
	for _, o := range []string{
		SpanOutcomeCompleted,
		SpanOutcomeHandedOff,
		SpanOutcomeAbandoned,
		SpanOutcomeExpired,
		SpanOutcomeTakenOver,
	} {
		if !ValidSpanOutcome(o) {
			t.Errorf("ValidSpanOutcome(%q) = false, want true", o)
		}
	}
	for _, bad := range []string{"", "done", "interrupted", "COMPLETED", "other"} {
		if ValidSpanOutcome(bad) {
			t.Errorf("ValidSpanOutcome(%q) = true, want false", bad)
		}
	}

	for _, k := range []string{SpanGitKindWork, SpanGitKindMerged} {
		if !ValidSpanGitKind(k) {
			t.Errorf("ValidSpanGitKind(%q) = false, want true", k)
		}
	}
	for _, bad := range []string{"", "WORK", "rebase", "squash"} {
		if ValidSpanGitKind(bad) {
			t.Errorf("ValidSpanGitKind(%q) = true, want false", bad)
		}
	}
}

func TestValidGitSHAAndPrefix(t *testing.T) {
	full := "0123456789abcdef0123456789abcdef01234567"
	if !ValidGitSHA(full) {
		t.Errorf("ValidGitSHA(%q) = false, want true", full)
	}
	for _, bad := range []string{
		"",
		"0123456",
		full[:39],
		full + "0",
		strings.ToUpper(full),
		"0123456789abcdef0123456789abcdef0123456g",
		" " + full,
		full + "\n",
	} {
		if ValidGitSHA(bad) {
			t.Errorf("ValidGitSHA(%q) = true, want false", bad)
		}
	}

	for _, good := range []string{
		"abc1234",
		"0123456789abcdef",
		full,
	} {
		if !ValidGitSHAPrefix(good) {
			t.Errorf("ValidGitSHAPrefix(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{
		"",
		"abc123",
		"ABC1234",
		"abc123g",
		full + "a",
		"abc1234%",
		"abc1234_",
	} {
		if ValidGitSHAPrefix(bad) {
			t.Errorf("ValidGitSHAPrefix(%q) = true, want false", bad)
		}
	}
}

func TestCleanSpanRepoID(t *testing.T) {
	goodCases := []struct {
		in   string
		want string
	}{
		{"https://github.com/org/repo.git", "github.com/org/repo"},
		{"https://GitHub.com/Org/Repo/", "github.com/Org/Repo"},
		{"http://gitlab.example.com/group/sub/repo.git", "gitlab.example.com/group/sub/repo"},
		{"ssh://github.com/org/repo.git", "github.com/org/repo"},
		{"github.com/org/repo", "github.com/org/repo"},
		{"  github.com/org/repo.git  ", "github.com/org/repo"},
		{"local:my-repo", "local:my-repo"},
		{"local:a0._-z9", "local:a0._-z9"},
		{"local:" + strings.Repeat("a", 128), "local:" + strings.Repeat("a", 128)},
	}
	for _, tc := range goodCases {
		got, msg, ok := CleanSpanRepoID(tc.in)
		if !ok || got != tc.want {
			t.Errorf("CleanSpanRepoID(%q) = (%q, %q, %v), want (%q, \"\", true)", tc.in, got, msg, ok, tc.want)
		}
	}

	badCases := []string{
		"",
		"   ",
		"/home/user/repo",
		"/var/lib/repo",
		"/",
		"~/repo",
		"~",
		`C:\repo`,
		"C:/repo",
		`d:\work\proj`,
		`\\server\share`,
		`\server\share`,
		"file:///tmp/repo",
		"https://token@github.com/a/b",
		"https://user:pass@github.com/a/b.git",
		"ssh://user@github.com/a/b.git",
		"git@github.com:org/repo.git",
		"local:",
		"local:Upper",
		"local:-leading-dash",
		"local:has/slash",
		"local:has space",
		"local:" + strings.Repeat("a", 129),
		"./relative/repo",
		"../parent/repo",
		"github.com/org/../secret",
		"github.com",
		"just-a-word",
		"github.com/org/repo\n",
		"github.com/org/\x00repo",
		"github.com/" + strings.Repeat("a", MaxLocationRemoteRunes),
	}
	for _, bad := range badCases {
		if got, _, ok := CleanSpanRepoID(bad); ok {
			t.Errorf("CleanSpanRepoID(%q) accepted as %q, want reject", bad, got)
		}
	}
}

func TestCleanSpanBranch(t *testing.T) {
	got, _, ok := CleanSpanBranch("  feat/work-span  ")
	if !ok || got != "feat/work-span" {
		t.Errorf("CleanSpanBranch trimmed = (%q, %v)", got, ok)
	}
	if _, _, ok := CleanSpanBranch(strings.Repeat("b", MaxSpanBranchRunes)); !ok {
		t.Error("MaxSpanBranchRunes rejected")
	}
	for _, bad := range []string{
		"",
		"   ",
		strings.Repeat("b", MaxSpanBranchRunes+1),
		"feat/line\nbreak",
		"feat/\x00null",
		"feat/\ttab",
	} {
		if _, _, ok := CleanSpanBranch(bad); ok {
			t.Errorf("CleanSpanBranch(%q) accepted", bad)
		}
	}
}

func TestCleanCommitSubject(t *testing.T) {
	got, _, ok := CleanCommitSubject("  feat(model): add work span types  ")
	if !ok || got != "feat(model): add work span types" {
		t.Errorf("CleanCommitSubject trimmed = (%q, %v)", got, ok)
	}
	if _, _, ok := CleanCommitSubject(strings.Repeat("가", MaxCommitSubjectRunes)); !ok {
		t.Error("MaxCommitSubjectRunes rejected")
	}
	for _, bad := range []string{
		"",
		"   ",
		strings.Repeat("가", MaxCommitSubjectRunes+1),
		"line1\nline2",
		"line1\r\nline2",
		"subject\n",
		"tab\there",
		"nul\x00byte",
		"del\x7fchar",
	} {
		if _, _, ok := CleanCommitSubject(bad); ok {
			t.Errorf("CleanCommitSubject(%q) accepted", bad)
		}
	}
}

func TestCleanSpanModel(t *testing.T) {
	got, _, ok := CleanSpanModel("  claude-sonnet-4-5  ")
	if !ok || got != "claude-sonnet-4-5" {
		t.Errorf("CleanSpanModel trimmed = (%q, %v)", got, ok)
	}
	if _, _, ok := CleanSpanModel(strings.Repeat("m", MaxSpanModelRunes)); !ok {
		t.Error("MaxSpanModelRunes rejected")
	}
	for _, bad := range []string{
		"",
		"   ",
		strings.Repeat("m", MaxSpanModelRunes+1),
		"model\nname",
		"model\tname",
		"모델명",
		"model\x7f",
	} {
		if _, _, ok := CleanSpanModel(bad); ok {
			t.Errorf("CleanSpanModel(%q) accepted", bad)
		}
	}
}

func TestCleanSpanSummary(t *testing.T) {
	got, _, ok := CleanSpanSummary("  스키마와 공유 모델 구현 완료  ")
	if !ok || got != "스키마와 공유 모델 구현 완료" {
		t.Errorf("CleanSpanSummary trimmed = (%q, %v)", got, ok)
	}
	if _, _, ok := CleanSpanSummary(strings.Repeat("가", MaxSpanSummaryRunes)); !ok {
		t.Error("MaxSpanSummaryRunes rejected")
	}
	for _, bad := range []string{
		"",
		"   ",
		strings.Repeat("가", MaxSpanSummaryRunes+1),
		"line1\nline2",
		"ctrl\x1fchar",
	} {
		if _, _, ok := CleanSpanSummary(bad); ok {
			t.Errorf("CleanSpanSummary(%q) accepted", bad)
		}
	}
}

func TestIssueWorkSpanCountsJSONAndSummary(t *testing.T) {
	// Zero counts must be omitted from JSON for backwards compatibility.
	zeroIssue := Issue{Key: "PROJ-1", Project: "PROJ", Number: 1, Title: "t"}
	rawZero, err := json.Marshal(zeroIssue)
	if err != nil {
		t.Fatalf("marshal zero issue: %v", err)
	}
	var mZero map[string]any
	if err := json.Unmarshal(rawZero, &mZero); err != nil {
		t.Fatalf("unmarshal zero issue: %v", err)
	}
	if _, ok := mZero["work_span_count"]; ok {
		t.Errorf("zero work_span_count should be omitted, got %v", mZero["work_span_count"])
	}
	if _, ok := mZero["git_commit_count"]; ok {
		t.Errorf("zero git_commit_count should be omitted, got %v", mZero["git_commit_count"])
	}

	// Non-zero counts must serialize and propagate through Summary().
	counted := Issue{
		Key:            "PROJ-2",
		Project:        "PROJ",
		Number:         2,
		Title:          "t2",
		WorkSpanCount:  3,
		GitCommitCount: 7,
	}
	sum := counted.Summary()
	if sum.WorkSpanCount != 3 || sum.GitCommitCount != 7 {
		t.Fatalf("Summary counts = (%d, %d), want (3, 7)", sum.WorkSpanCount, sum.GitCommitCount)
	}
	rawSum, err := json.Marshal(sum)
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}
	var mSum map[string]any
	if err := json.Unmarshal(rawSum, &mSum); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if mSum["work_span_count"] != float64(3) || mSum["git_commit_count"] != float64(7) {
		t.Errorf("summary json counts = (%v, %v), want (3, 7)", mSum["work_span_count"], mSum["git_commit_count"])
	}
}

func TestTraceModelAndSpanEvents(t *testing.T) {
	tr := Trace{
		Actor:      "worker",
		SessionID:  "sess-1",
		ClientHost: "devbox",
		Model:      "gpt-5.4",
	}
	if tr.Model != "gpt-5.4" {
		t.Fatalf("Trace.Model = %q, want gpt-5.4", tr.Model)
	}
	if EventSpanStarted != "span.started" || EventSpanEnded != "span.ended" || EventSpanGitRecorded != "span.git_recorded" {
		t.Fatalf("unexpected span event constants: %q %q %q", EventSpanStarted, EventSpanEnded, EventSpanGitRecorded)
	}
	if MaxSpanRangeCommits != 200 {
		t.Fatalf("MaxSpanRangeCommits = %d, want 200", MaxSpanRangeCommits)
	}
}

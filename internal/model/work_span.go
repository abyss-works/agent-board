package model

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Work span outcome values recorded when a work span ends.
const (
	SpanOutcomeCompleted = "completed"
	SpanOutcomeHandedOff = "handed_off"
	SpanOutcomeAbandoned = "abandoned"
	SpanOutcomeExpired   = "expired"
	SpanOutcomeTakenOver = "taken_over"
)

// Work span Git range kinds.
const (
	SpanGitKindWork   = "work"
	SpanGitKindMerged = "merged"
)

// Work span and Git attribution field limits.
const (
	MaxSpanRangeCommits   = 200
	MaxCommitSubjectRunes = 200
	MaxSpanModelRunes     = 128
	MaxSpanSummaryRunes   = 500
	MaxSpanBranchRunes    = 255
)

var (
	gitSHARE        = regexp.MustCompile(`^[0-9a-f]{40}$`)
	gitSHAPrefixRE  = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	localRepoIDRE   = regexp.MustCompile(`^local:[a-z0-9][a-z0-9._-]{0,127}$`)
	winDrivePathRE  = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
	remoteHostChars = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
)

// ValidSpanOutcome reports whether s is one of the allowed work span outcomes.
func ValidSpanOutcome(s string) bool {
	switch s {
	case SpanOutcomeCompleted, SpanOutcomeHandedOff, SpanOutcomeAbandoned, SpanOutcomeExpired, SpanOutcomeTakenOver:
		return true
	}
	return false
}

// ValidSpanGitKind reports whether s is one of the allowed Git range kinds.
func ValidSpanGitKind(s string) bool {
	return s == SpanGitKindWork || s == SpanGitKindMerged
}

// ValidGitSHA reports whether s is a 40-character lowercase hexadecimal Git SHA.
func ValidGitSHA(s string) bool {
	return gitSHARE.MatchString(s)
}

// ValidGitSHAPrefix reports whether s is a 7-to-40-character lowercase
// hexadecimal Git SHA prefix.
func ValidGitSHAPrefix(s string) bool {
	return gitSHAPrefixRE.MatchString(s)
}

// CleanSpanRepoID validates and normalizes a repository identifier for a work
// span Git range. It rejects filesystem paths, backslashes, URL userinfo, and
// control characters. Valid remotes are normalized via NormalizeRepoRemote;
// local-only repositories must match ^local:[a-z0-9][a-z0-9._-]{0,127}$.
func CleanSpanRepoID(raw string) (string, string, bool) {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", "제어 문자를 넣을 수 없습니다.", false
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "저장소 식별자가 비어 있을 수 없습니다.", false
	}
	if strings.HasPrefix(trimmed, "local:") {
		if !localRepoIDRE.MatchString(trimmed) {
			return "", "로컬 저장소 식별자는 local:<소문자·숫자·._- 1~128자> 형식이어야 합니다.", false
		}
		return trimmed, "", true
	}
	if strings.HasPrefix(trimmed, "/") ||
		strings.HasPrefix(trimmed, "~") ||
		strings.HasPrefix(trimmed, ".") ||
		strings.Contains(trimmed, `\`) ||
		winDrivePathRE.MatchString(trimmed) {
		return "", "파일시스템 경로는 저장소 식별자로 쓸 수 없습니다.", false
	}
	if strings.Contains(trimmed, "@") {
		return "", "자격 증명(userinfo)이 포함된 원격 URL은 쓸 수 없습니다.", false
	}
	if schemeSep := strings.Index(trimmed, "://"); schemeSep >= 0 {
		scheme := strings.ToLower(trimmed[:schemeSep])
		if scheme == "file" || scheme == "" {
			return "", "파일 경로 스킴은 저장소 식별자로 쓸 수 없습니다.", false
		}
		u, err := url.Parse(trimmed)
		if err != nil || u.User != nil || u.Hostname() == "" {
			return "", "올바른 원격 저장소 URL이 아닙니다.", false
		}
	}

	norm := NormalizeRepoRemote(trimmed)
	if norm == "" || utf8.RuneCountInString(norm) > MaxLocationRemoteRunes {
		return "", fmt.Sprintf("저장소 식별자는 1~%d자여야 합니다.", MaxLocationRemoteRunes), false
	}
	if strings.HasPrefix(norm, "/") || strings.Contains(norm, "@") || strings.Contains(norm, `\`) || strings.ContainsAny(norm, " \t") {
		return "", "올바른 저장소 식별자 형식이 아닙니다.", false
	}
	slashIdx := strings.IndexByte(norm, '/')
	if slashIdx <= 0 || slashIdx == len(norm)-1 {
		return "", "저장소 식별자는 host/owner/repo 또는 local:<slug> 형식이어야 합니다.", false
	}
	host := strings.ToLower(norm[:slashIdx])
	if !remoteHostChars.MatchString(host) {
		return "", "올바른 원격 호스트 형식이 아닙니다.", false
	}
	repoPath := cleanRemotePath(norm[slashIdx+1:])
	if repoPath == "" {
		return "", "저장소 식별자는 host/owner/repo 또는 local:<slug> 형식이어야 합니다.", false
	}
	for _, seg := range strings.Split(repoPath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", "저장소 경로에 빈 세그먼트나 상대 경로를 넣을 수 없습니다.", false
		}
	}
	norm = host + "/" + repoPath
	if utf8.RuneCountInString(norm) > MaxLocationRemoteRunes {
		return "", fmt.Sprintf("저장소 식별자는 1~%d자여야 합니다.", MaxLocationRemoteRunes), false
	}
	return norm, "", true
}

// CleanSpanBranch checks a Git branch name and returns it with surrounding
// whitespace trimmed. Control characters are rejected before trimming; the
// trimmed string must be 1..MaxSpanBranchRunes runes.
func CleanSpanBranch(raw string) (string, string, bool) {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", "제어 문자를 넣을 수 없습니다.", false
		}
	}
	trimmed := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(trimmed); n < 1 || n > MaxSpanBranchRunes {
		return "", fmt.Sprintf("앞뒤 공백 제거 후 1~%d자여야 합니다.", MaxSpanBranchRunes), false
	}
	return trimmed, "", true
}

// CleanCommitSubject checks a one-line commit subject and returns it with
// surrounding whitespace trimmed. Control characters and newlines are rejected
// before trimming; the trimmed string must be 1..MaxCommitSubjectRunes runes.
func CleanCommitSubject(raw string) (string, string, bool) {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", "제어 문자나 줄바꿈을 넣을 수 없습니다.", false
		}
	}
	trimmed := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(trimmed); n < 1 || n > MaxCommitSubjectRunes {
		return "", fmt.Sprintf("앞뒤 공백 제거 후 1~%d자여야 합니다.", MaxCommitSubjectRunes), false
	}
	return trimmed, "", true
}

// CleanSpanModel checks an optional model identifier and returns it with
// surrounding whitespace trimmed. Only printable ASCII characters are allowed
// and the trimmed string must be 1..MaxSpanModelRunes characters.
func CleanSpanModel(raw string) (string, string, bool) {
	for _, r := range raw {
		if unicode.IsControl(r) || r < 0x20 || r > 0x7e {
			return "", "출력 가능한 ASCII 문자만 넣을 수 있습니다.", false
		}
	}
	trimmed := strings.TrimSpace(raw)
	if n := len(trimmed); n < 1 || n > MaxSpanModelRunes {
		return "", fmt.Sprintf("앞뒤 공백 제거 후 1~%d자여야 합니다.", MaxSpanModelRunes), false
	}
	return trimmed, "", true
}

// CleanSpanSummary checks a work span summary and returns it with surrounding
// whitespace trimmed. Control characters are rejected before trimming; the
// trimmed string must be 1..MaxSpanSummaryRunes runes.
func CleanSpanSummary(raw string) (string, string, bool) {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", "제어 문자를 넣을 수 없습니다.", false
		}
	}
	trimmed := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(trimmed); n < 1 || n > MaxSpanSummaryRunes {
		return "", fmt.Sprintf("앞뒤 공백 제거 후 1~%d자여야 합니다.", MaxSpanSummaryRunes), false
	}
	return trimmed, "", true
}

// WorkSpan records one session's bounded period of work on an issue.
type WorkSpan struct {
	ID           int64              `json:"id"`
	Issue        string             `json:"issue"`
	Actor        string             `json:"actor"`
	SessionID    string             `json:"session_id"`
	UserID       *string            `json:"user_id,omitempty"`
	ClientHost   string             `json:"client_host"`
	Model        *string            `json:"model,omitempty"`
	ClaimID      *int64             `json:"claim_id,omitempty"`
	ParentSpanID *int64             `json:"parent_span_id,omitempty"`
	StartedAt    Time               `json:"started_at"`
	EndedAt      *Time              `json:"ended_at"`
	Outcome      *string            `json:"outcome"`
	Summary      *string            `json:"summary,omitempty"`
	Active       bool               `json:"active"`
	GitRanges    []WorkSpanGitRange `json:"git_ranges,omitempty"`
}

// WorkSpanGitRange records a repository commit range produced during a work span.
type WorkSpanGitRange struct {
	ID             int64               `json:"id"`
	SpanID         int64               `json:"span_id"`
	Kind           string              `json:"kind"`
	RepoID         string              `json:"repo_id"`
	Branch         string              `json:"branch"`
	BaseSHA        string              `json:"base_sha"`
	HeadSHA        *string             `json:"head_sha,omitempty"`
	IntegrationSHA *string             `json:"integration_sha,omitempty"`
	CommitCount    int                 `json:"commit_count"`
	RecordedAt     Time                `json:"recorded_at"`
	Commits        []WorkSpanGitCommit `json:"commits,omitempty"`
}

// WorkSpanGitCommit records one commit inside a work span Git range.
type WorkSpanGitCommit struct {
	ID           int64  `json:"id"`
	RangeID      int64  `json:"range_id"`
	Seq          int    `json:"seq"`
	SHA          string `json:"sha"`
	Subject      string `json:"subject"`
	FilesChanged int    `json:"files_changed"`
	CommittedAt  *Time  `json:"committed_at,omitempty"`
}

// CommitAttribution links a Git commit SHA (or integration SHA) back to the
// work span, issue, epic, and session that produced it.
type CommitAttribution struct {
	SHA           string  `json:"sha"`
	Subject       string  `json:"subject,omitempty"`
	FilesChanged  int     `json:"files_changed,omitempty"`
	CommittedAt   *Time   `json:"committed_at,omitempty"`
	MatchedBy     string  `json:"matched_by"`
	RepoID        string  `json:"repo_id"`
	Branch        string  `json:"branch"`
	Kind          string  `json:"kind"`
	RangeID       int64   `json:"range_id"`
	SpanID        int64   `json:"span_id"`
	Issue         string  `json:"issue"`
	EpicKey       *string `json:"epic_key,omitempty"`
	Actor         string  `json:"actor"`
	SessionID     string  `json:"session_id"`
	UserID        *string `json:"user_id,omitempty"`
	ClientHost    string  `json:"client_host"`
	Model         *string `json:"model,omitempty"`
	SpanStartedAt Time    `json:"span_started_at"`
	SpanEndedAt   *Time   `json:"span_ended_at,omitempty"`
	SpanOutcome   *string `json:"span_outcome,omitempty"`
}

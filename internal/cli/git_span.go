package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

// spanRepoSnapshot is the privacy-safe Git metadata collected from one local
// repository directory. Dir is used only to run local git commands and is never
// serialized or transmitted to the server.
type spanRepoSnapshot struct {
	Dir     string
	RepoID  string
	Branch  string
	HeadSHA string
}

// spanCommitSnapshot is one commit entry sent to POST /v1/spans/{id}/git.
type spanCommitSnapshot struct {
	SHA          string  `json:"sha"`
	Subject      string  `json:"subject"`
	FilesChanged int     `json:"files_changed"`
	CommittedAt  *string `json:"committed_at,omitempty"`
}

// localRepoSlug builds a privacy-safe local:<slug> identifier from the
// repository directory basename. It never includes parent path segments.
func localRepoSlug(topDir string) string {
	base := strings.ToLower(strings.TrimSpace(filepath.Base(filepath.Clean(topDir))))
	var b strings.Builder
	for _, r := range base {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	slug := strings.TrimLeft(b.String(), "._-")
	if len(slug) > 128 {
		slug = slug[:128]
	}
	if slug == "" {
		slug = "repo"
	}
	candidate := "local:" + slug
	if cleaned, _, ok := model.CleanSpanRepoID(candidate); ok {
		return cleaned
	}
	return "local:repo"
}

// spanRepoID returns a normalized remote identifier (host/owner/repo) without
// credentials, or local:<basename-slug> when the repository has no valid remote.
func spanRepoID(dir, topDir string) string {
	if raw := remoteURL(dir); raw != "" {
		if cleaned, _, ok := model.CleanSpanRepoID(raw); ok {
			return cleaned
		}
	}
	return localRepoSlug(topDir)
}

// collectSpanRepos inspects all repositories resolved from flagged --repo paths,
// .agb.json location.repos, or the current working directory. Non-git folders
// and repositories without a HEAD commit are skipped without error.
func collectSpanRepos(flagged []string) ([]spanRepoSnapshot, error) {
	dirs, err := locationRepos(flagged)
	if err != nil {
		return nil, err
	}
	seenTop := make(map[string]bool, len(dirs))
	out := make([]spanRepoSnapshot, 0, len(dirs))
	for _, dir := range dirs {
		top, err := git(dir, "rev-parse", "--show-toplevel")
		if err != nil || strings.TrimSpace(top) == "" {
			continue
		}
		normTop := filepath.Clean(top)
		if seenTop[normTop] {
			continue
		}
		seenTop[normTop] = true

		headRaw, err := git(dir, "rev-parse", "--verify", "--quiet", "HEAD")
		if err != nil {
			continue
		}
		headSHA := strings.ToLower(strings.TrimSpace(headRaw))
		if !model.ValidGitSHA(headSHA) {
			continue
		}

		branchRaw, err := git(dir, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil || strings.TrimSpace(branchRaw) == "" {
			branchRaw = "HEAD"
		}
		branch, _, ok := model.CleanSpanBranch(branchRaw)
		if !ok {
			branch = "HEAD"
		}

		out = append(out, spanRepoSnapshot{
			Dir:     dir,
			RepoID:  spanRepoID(dir, normTop),
			Branch:  branch,
			HeadSHA: headSHA,
		})
	}
	return out, nil
}

// cleanSubjectForSpan sanitizes a commit subject to 1..MaxCommitSubjectRunes
// without control characters or newlines.
func cleanSubjectForSpan(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsControl(r) {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	s := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(s) > model.MaxCommitSubjectRunes {
		runes := []rune(s)
		s = strings.TrimSpace(string(runes[:model.MaxCommitSubjectRunes]))
	}
	if s == "" {
		return "(no subject)"
	}
	return s
}

// collectSpanCommits collects up to model.MaxSpanRangeCommits commits in
// chronological order between baseSHA..headSHA along with the true total count.
func collectSpanCommits(dir, baseSHA, headSHA string) ([]spanCommitSnapshot, int) {
	if baseSHA == "" || headSHA == "" || baseSHA == headSHA {
		return nil, 0
	}
	if _, err := git(dir, "rev-parse", "--verify", "--quiet", baseSHA+"^{commit}"); err != nil {
		return nil, 0
	}
	if _, err := git(dir, "rev-parse", "--verify", "--quiet", headSHA+"^{commit}"); err != nil {
		return nil, 0
	}

	revRange := baseSHA + ".." + headSHA
	countRaw, err := git(dir, "rev-list", "--count", revRange)
	if err != nil {
		return nil, 0
	}
	totalCount, err := strconv.Atoi(strings.TrimSpace(countRaw))
	if err != nil || totalCount <= 0 {
		return nil, 0
	}

	logOut, err := git(dir, "log", "--reverse",
		fmt.Sprintf("--max-count=%d", model.MaxSpanRangeCommits),
		"--format=%x1e%H%x1f%s%x1f%cI",
		"--numstat",
		revRange,
	)
	if err != nil || strings.TrimSpace(logOut) == "" {
		return nil, totalCount
	}

	chunks := strings.Split(logOut, "\x1e")
	commits := make([]spanCommitSnapshot, 0, len(chunks))
	for _, chunk := range chunks {
		chunk = strings.TrimPrefix(chunk, "\r\n")
		chunk = strings.TrimPrefix(chunk, "\n")
		if strings.TrimSpace(chunk) == "" {
			continue
		}
		lines := strings.Split(chunk, "\n")
		parts := strings.Split(strings.TrimRight(lines[0], "\r"), "\x1f")
		if len(parts) < 2 {
			continue
		}
		sha := strings.ToLower(strings.TrimSpace(parts[0]))
		if !model.ValidGitSHA(sha) {
			continue
		}
		subj := cleanSubjectForSpan(parts[1])
		var committedAt *string
		if len(parts) >= 3 {
			if ts := strings.TrimSpace(parts[2]); ts != "" {
				committedAt = &ts
			}
		}
		filesChanged := 0
		for _, l := range lines[1:] {
			l = strings.TrimRight(l, "\r")
			if strings.Contains(l, "\t") {
				filesChanged++
			}
		}
		commits = append(commits, spanCommitSnapshot{
			SHA:          sha,
			Subject:      subj,
			FilesChanged: filesChanged,
			CommittedAt:  committedAt,
		})
	}
	if totalCount < len(commits) {
		totalCount = len(commits)
	}
	return commits, totalCount
}

// existingWorkBaseSHA looks up the previously recorded work range base_sha for
// repoID/branch on sp, falling back to any work range for repoID.
func existingWorkBaseSHA(sp model.WorkSpan, repoID, branch string) string {
	fallback := ""
	for _, r := range sp.GitRanges {
		if r.Kind != model.SpanGitKindWork || r.RepoID != repoID {
			continue
		}
		if r.Branch == branch {
			return r.BaseSHA
		}
		if fallback == "" {
			fallback = r.BaseSHA
		}
	}
	return fallback
}

func isWorkSpanUnsupported(err error) bool {
	var ae *client.Error
	return errors.As(err, &ae) && ae.Status == http.StatusNotImplemented
}

// recordSpanBaseSnapshots records base_sha for each resolved Git repository on spanID.
func (a *App) recordSpanBaseSnapshots(ctx context.Context, c *client.Client, spanID int64, repos []string) int {
	snaps, err := collectSpanRepos(repos)
	if err != nil {
		fmt.Fprintf(a.Stderr, "agb: 경고: 작업 구간 Git 저장소 목록을 읽지 못했습니다: %v\n", err)
		return 0
	}
	return a.recordSpanBaseSnapshotsFor(ctx, c, spanID, snaps)
}

func (a *App) recordSpanBaseSnapshotsFor(ctx context.Context, c *client.Client, spanID int64, snaps []spanRepoSnapshot) int {
	recorded := 0
	for _, r := range snaps {
		body := map[string]any{
			"kind":     model.SpanGitKindWork,
			"repo_id":  r.RepoID,
			"branch":   r.Branch,
			"base_sha": r.HeadSHA,
		}
		if _, err := c.RecordSpanGit(ctx, spanID, body); err != nil {
			if isWorkSpanUnsupported(err) {
				return recorded
			}
			fmt.Fprintf(a.Stderr, "agb: 경고: 작업 구간 base_sha 기록에 실패했습니다 (%s): %v\n", r.RepoID, err)
			continue
		}
		recorded++
	}
	return recorded
}

// recordSpanEndSnapshots records head_sha and base..head commits for each
// resolved Git repository on sp.
func (a *App) recordSpanEndSnapshots(ctx context.Context, c *client.Client, sp model.WorkSpan, repos []string, integrationSHA string) int {
	snaps, err := collectSpanRepos(repos)
	if err != nil {
		fmt.Fprintf(a.Stderr, "agb: 경고: 작업 구간 Git 저장소 목록을 읽지 못했습니다: %v\n", err)
		return 0
	}
	return a.recordSpanEndSnapshotsFor(ctx, c, sp, snaps, integrationSHA)
}

func (a *App) recordSpanEndSnapshotsFor(ctx context.Context, c *client.Client, sp model.WorkSpan, snaps []spanRepoSnapshot, integrationSHA string) int {
	recorded := 0
	for _, r := range snaps {
		baseSHA := existingWorkBaseSHA(sp, r.RepoID, r.Branch)
		if baseSHA == "" {
			baseSHA = r.HeadSHA
		}
		commits, count := collectSpanCommits(r.Dir, baseSHA, r.HeadSHA)
		body := map[string]any{
			"kind":         model.SpanGitKindWork,
			"repo_id":      r.RepoID,
			"branch":       r.Branch,
			"base_sha":     baseSHA,
			"head_sha":     r.HeadSHA,
			"commit_count": count,
		}
		if len(commits) > 0 {
			body["commits"] = commits
		}
		if integrationSHA != "" {
			body["integration_sha"] = integrationSHA
		}
		if _, err := c.RecordSpanGit(ctx, sp.ID, body); err != nil {
			if isWorkSpanUnsupported(err) {
				return recorded
			}
			fmt.Fprintf(a.Stderr, "agb: 경고: 작업 구간 Git 커밋 기록에 실패했습니다 (%s): %v\n", r.RepoID, err)
			continue
		}
		recorded++
	}
	return recorded
}

// findSessionSpan picks the target span for (actor, sessionID) from a list
// ordered newest-first. When activeOnly is true, only open spans match.
func findSessionSpan(spans []model.WorkSpan, actor, sessionID string, activeOnly bool) *model.WorkSpan {
	for i := range spans {
		if spans[i].Actor == actor && spans[i].SessionID == sessionID && spans[i].Active {
			return &spans[i]
		}
	}
	if activeOnly {
		return nil
	}
	for i := range spans {
		if spans[i].Actor == actor && spans[i].SessionID == sessionID {
			return &spans[i]
		}
	}
	return nil
}

// autoSnapshotIssueStart captures base_sha across all configured repositories
// onto the calling session's open work span for issueKey. It silently ignores
// SQLite servers (501) and non-git directories.
func (a *App) autoSnapshotIssueStart(ctx context.Context, c *client.Client, issueKey string, repos []string) {
	snaps, err := collectSpanRepos(repos)
	if err != nil || len(snaps) == 0 {
		return
	}
	resp, err := c.ListIssueSpans(ctx, issueKey, client.Page{Limit: 20})
	if err != nil {
		return
	}
	list, err := decode[listOf[model.WorkSpan]](resp)
	if err != nil {
		return
	}
	sp := findSessionSpan(list.Items, c.Actor, c.SessionID, true)
	if sp == nil {
		return
	}
	a.recordSpanBaseSnapshotsFor(ctx, c, sp.ID, snaps)
}

// autoSnapshotIssueEnd captures head_sha and base..head commits across all
// configured repositories onto the calling session's latest work span for
// issueKey. It silently ignores SQLite servers (501) and non-git directories.
func (a *App) autoSnapshotIssueEnd(ctx context.Context, c *client.Client, issueKey string, repos []string) {
	snaps, err := collectSpanRepos(repos)
	if err != nil || len(snaps) == 0 {
		return
	}
	resp, err := c.ListIssueSpans(ctx, issueKey, client.Page{Limit: 20})
	if err != nil {
		return
	}
	list, err := decode[listOf[model.WorkSpan]](resp)
	if err != nil {
		return
	}
	sp := findSessionSpan(list.Items, c.Actor, c.SessionID, false)
	if sp == nil {
		return
	}
	a.recordSpanEndSnapshotsFor(ctx, c, *sp, snaps, "")
}

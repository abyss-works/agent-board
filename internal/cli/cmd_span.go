package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

var spanCmd = &command{
	name:    "span",
	summary: "작업 구간 관리 (시작·종료·Git 범위 기록·목록)",
	subs:    []*command{spanStartCmd, spanEndCmd, spanGitCmd, spanListCmd},
}

var commitCmd = &command{
	name:    "commit",
	summary: "Git 커밋 SHA 역조회",
	subs:    []*command{commitShowCmd},
}

// resolveSpanTarget resolves either a numeric span ID or an issue key into a
// WorkSpan. When activeOnly is true, issue-key lookup matches only an open span
// of the calling session; otherwise it falls back to the latest span of the
// calling session on that issue.
func resolveSpanTarget(ctx context.Context, c *client.Client, target string, activeOnly bool) (model.WorkSpan, error) {
	if id, err := strconv.ParseInt(target, 10, 64); err == nil && id > 0 {
		resp, err := c.GetWorkSpan(ctx, id)
		if err != nil {
			return model.WorkSpan{}, err
		}
		return decode[model.WorkSpan](resp)
	}
	resp, err := c.ListIssueSpans(ctx, target, client.Page{Limit: 50})
	if err != nil {
		return model.WorkSpan{}, err
	}
	list, err := decode[listOf[model.WorkSpan]](resp)
	if err != nil {
		return model.WorkSpan{}, err
	}
	sp := findSessionSpan(list.Items, c.Actor, c.SessionID, activeOnly)
	if sp == nil {
		if activeOnly {
			return model.WorkSpan{}, fmt.Errorf("이슈 %s에 현재 세션(%s/%s)의 열린 작업 구간이 없습니다.", target, c.Actor, c.SessionID)
		}
		return model.WorkSpan{}, fmt.Errorf("이슈 %s에 현재 세션(%s/%s)의 작업 구간이 없습니다.", target, c.Actor, c.SessionID)
	}
	return *sp, nil
}

// resolveGitSHA resolves a 40-char SHA or a git revision in dir to a 40-char lowercase SHA.
func resolveGitSHA(dir, raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if model.ValidGitSHA(trimmed) {
		return trimmed, nil
	}
	resolved, err := git(dir, "rev-parse", "--verify", "--quiet", raw+"^{commit}")
	if err != nil {
		return "", usageErrorf("Git SHA %q 를 해석하지 못했습니다 (40자 소문자 16진수 또는 유효한 커밋 참조여야 합니다).", raw)
	}
	resolved = strings.ToLower(strings.TrimSpace(resolved))
	if !model.ValidGitSHA(resolved) {
		return "", usageErrorf("Git SHA %q 형식이 올바르지 않습니다.", raw)
	}
	return resolved, nil
}

var spanStartCmd = &command{
	name:    "start",
	summary: "이슈에 작업 구간 시작 (기본으로 다중 저장소 base_sha 자동 기록)",
	usage: `사용법: agb span start <ISSUE_KEY> [--summary <요약>] [--model <모델>] [--parent-span <ID>] [--repo <폴더>]... [--no-git]

옵션:
  --summary <요약>        작업 구간 요약 (1~500자)
  --model <모델>          실행 모델명 (미지정 시 AGB_MODEL 환경변수 사용)
  --parent-span <ID>      상위 작업 구간 ID
  --repo <폴더>           base_sha 를 기록할 저장소 (반복 가능, 기본 .agb.json location.repos 또는 현재 저장소)
  --no-git                Git base_sha 자동 기록 생략
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("span start", g)
		var summary, modelName string
		var parentSpan int64
		var repos stringList
		var noGit bool
		fs.StringVar(&summary, "summary", "", "")
		fs.StringVar(&modelName, "model", "", "")
		fs.Int64Var(&parentSpan, "parent-span", 0, "")
		fs.Var(&repos, "repo", "")
		fs.BoolVar(&noGit, "no-git", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		issueKey, err := one(pos, "<ISSUE_KEY>")
		if err != nil {
			return err
		}
		if isSet(fs, "parent-span") && parentSpan < 1 {
			return usageErrorf("--parent-span 은 양의 정수여야 합니다.")
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		body := map[string]any{}
		if isSet(fs, "summary") {
			body["summary"] = summary
		}
		if isSet(fs, "model") {
			body["model"] = modelName
		}
		if isSet(fs, "parent-span") {
			body["parent_span_id"] = parentSpan
		}
		resp, err := c.StartWorkSpan(ctx, issueKey, body)
		if err != nil {
			return err
		}
		if !noGit {
			if sp, decErr := decode[model.WorkSpan](resp); decErr == nil && sp.ID > 0 {
				if a.recordSpanBaseSnapshots(ctx, c, sp.ID, repos) > 0 {
					if refreshed, refErr := c.GetWorkSpan(ctx, sp.ID); refErr == nil {
						resp = refreshed
					}
				}
			}
		}
		return a.emit(g, resp, a.renderWorkSpan)
	},
}

var spanEndCmd = &command{
	name:    "end",
	summary: "작업 구간 종료 (기본으로 다중 저장소 head_sha 및 커밋 자동 기록)",
	usage: `사용법: agb span end <SPAN_ID|ISSUE_KEY> --outcome <결과> [--summary <요약>] [--integration-sha <SHA>] [--repo <폴더>]... [--no-git]

옵션:
  --outcome <결과>        completed, handed_off, abandoned, expired, taken_over (필수)
  --summary <요약>        종료 요약 (1~500자)
  --integration-sha <SHA> 통합(병합·리베이스) 커밋 40자 SHA
  --repo <폴더>           커밋을 수집할 저장소 (반복 가능, 기본 .agb.json location.repos 또는 현재 저장소)
  --no-git                Git 커밋 자동 기록 생략
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("span end", g)
		var outcome, summary, integrationSHA string
		var repos stringList
		var noGit bool
		fs.StringVar(&outcome, "outcome", "", "")
		fs.StringVar(&summary, "summary", "", "")
		fs.StringVar(&integrationSHA, "integration-sha", "", "")
		fs.Var(&repos, "repo", "")
		fs.BoolVar(&noGit, "no-git", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		target, err := one(pos, "<SPAN_ID|ISSUE_KEY>")
		if err != nil {
			return err
		}
		if !isSet(fs, "outcome") || !model.ValidSpanOutcome(outcome) {
			return usageErrorf("--outcome 은 completed, handed_off, abandoned, expired, taken_over 중 하나여야 합니다.")
		}
		if isSet(fs, "integration-sha") {
			integrationSHA = strings.ToLower(strings.TrimSpace(integrationSHA))
			if !model.ValidGitSHA(integrationSHA) {
				return usageErrorf("--integration-sha 는 40자 소문자 16진수 SHA여야 합니다.")
			}
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		sp, err := resolveSpanTarget(ctx, c, target, true)
		if err != nil {
			return err
		}
		if !noGit {
			a.recordSpanEndSnapshots(ctx, c, sp, repos, integrationSHA)
		}
		patch := map[string]any{"outcome": outcome}
		if isSet(fs, "summary") {
			patch["summary"] = summary
		}
		resp, err := c.UpdateWorkSpan(ctx, sp.ID, patch)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderWorkSpan)
	},
}

var spanGitCmd = &command{
	name:    "git",
	summary: "작업 구간에 Git 범위와 커밋 목록 명시 기록",
	usage: `사용법: agb span git <SPAN_ID|ISSUE_KEY> [--base <SHA>] [--head <SHA>] [--integration-sha <SHA>] [--kind work|merged] [--repo <폴더>]...

옵션:
  --base <SHA>            기준 커밋 SHA (생략 시 기존 work 범위의 base_sha 또는 현재 HEAD)
  --head <SHA>            끝 커밋 SHA (생략 시 현재 HEAD)
  --integration-sha <SHA> 통합 커밋 40자 SHA
  --kind <종류>           work(기본) 또는 merged
  --repo <폴더>           대상 저장소 (반복 가능, 기본 .agb.json location.repos 또는 현재 저장소)
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("span git", g)
		var baseFlag, headFlag, integrationSHA, kind string
		var repos stringList
		fs.StringVar(&baseFlag, "base", "", "")
		fs.StringVar(&headFlag, "head", "", "")
		fs.StringVar(&integrationSHA, "integration-sha", "", "")
		fs.StringVar(&kind, "kind", model.SpanGitKindWork, "")
		fs.Var(&repos, "repo", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		target, err := one(pos, "<SPAN_ID|ISSUE_KEY>")
		if err != nil {
			return err
		}
		if !model.ValidSpanGitKind(kind) {
			return usageErrorf("--kind 는 work 또는 merged 여야 합니다.")
		}
		if isSet(fs, "integration-sha") {
			integrationSHA = strings.ToLower(strings.TrimSpace(integrationSHA))
			if !model.ValidGitSHA(integrationSHA) {
				return usageErrorf("--integration-sha 는 40자 소문자 16진수 SHA여야 합니다.")
			}
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		sp, err := resolveSpanTarget(ctx, c, target, false)
		if err != nil {
			return err
		}
		snaps, err := collectSpanRepos(repos)
		if err != nil {
			return err
		}
		if len(snaps) == 0 {
			return fmt.Errorf("기록할 유효한 Git 저장소를 찾지 못했습니다.")
		}
		if len(snaps) > 1 && (isSet(fs, "base") || isSet(fs, "head")) {
			return usageErrorf("저장소가 여러 개일 때는 --base/--head 를 특정 저장소(--repo)와 함께 지정하세요.")
		}
		resps := make([]*client.Response, 0, len(snaps))
		for _, r := range snaps {
			headSHA := r.HeadSHA
			if isSet(fs, "head") {
				if headSHA, err = resolveGitSHA(r.Dir, headFlag); err != nil {
					return err
				}
			}
			baseSHA := existingWorkBaseSHA(sp, r.RepoID, r.Branch)
			if isSet(fs, "base") {
				if baseSHA, err = resolveGitSHA(r.Dir, baseFlag); err != nil {
					return err
				}
			}
			if baseSHA == "" {
				baseSHA = headSHA
			}
			commits, count := collectSpanCommits(r.Dir, baseSHA, headSHA)
			body := map[string]any{
				"kind":         kind,
				"repo_id":      r.RepoID,
				"branch":       r.Branch,
				"base_sha":     baseSHA,
				"head_sha":     headSHA,
				"commit_count": count,
			}
			if len(commits) > 0 {
				body["commits"] = commits
			}
			if integrationSHA != "" {
				body["integration_sha"] = integrationSHA
			}
			resp, err := c.RecordSpanGit(ctx, sp.ID, body)
			if err != nil {
				return err
			}
			resps = append(resps, resp)
		}
		if len(resps) == 1 {
			return a.emit(g, resps[0], a.renderWorkSpanGitRange)
		}
		return a.emitMany(g, resps, a.renderWorkSpanGitRange)
	},
}

var spanListCmd = &command{
	name:    "list",
	summary: "이슈·에픽·세션별 작업 구간 목록 조회",
	usage: `사용법: agb span list (--issue <KEY> | --epic <KEY> | --session <ACTOR/SESSION>) [--limit <N>] [--offset <N>]

옵션:
  --issue <KEY>               이슈 키 기준 조회
  --epic <KEY>                에픽 키 기준 롤업 조회
  --session <ACTOR/SESSION>   세션 기준 조회 (예: claude/sess-1)
  --limit <N>                 최대 200. 기본 50
  --offset <N>                페이지 오프셋
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("span list", g)
		var issueKey, epicKey, sessionTarget string
		var p client.Page
		fs.StringVar(&issueKey, "issue", "", "")
		fs.StringVar(&epicKey, "epic", "", "")
		fs.StringVar(&sessionTarget, "session", "", "")
		fs.IntVar(&p.Limit, "limit", 0, "")
		fs.IntVar(&p.Offset, "offset", 0, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		targets := 0
		if issueKey != "" {
			targets++
		}
		if epicKey != "" {
			targets++
		}
		if sessionTarget != "" {
			targets++
		}
		if targets != 1 {
			return usageErrorf("--issue, --epic, --session 중 정확히 하나를 지정하세요.")
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		var resp *client.Response
		switch {
		case issueKey != "":
			resp, err = c.ListIssueSpans(ctx, issueKey, p)
		case epicKey != "":
			resp, err = c.ListEpicSpans(ctx, epicKey, p)
		default:
			actor, sessID, ok := strings.Cut(sessionTarget, "/")
			if !ok || actor == "" || sessID == "" {
				return usageErrorf("--session 은 <ACTOR>/<SESSION> 형식이어야 합니다.")
			}
			resp, err = c.ListSessionSpans(ctx, actor, sessID, p)
		}
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderWorkSpanList)
	},
}

var commitShowCmd = &command{
	name:    "show",
	aliases: []string{"get"},
	summary: "Git 커밋 SHA 접두사로 귀속 작업 구간·이슈·세션 역조회",
	usage: `사용법: agb commit show <SHA> [--repo <REPO_ID>]

옵션:
  --repo <REPO_ID>        특정 저장소 식별자로 한정 (예: github.com/org/repo 또는 local:demo)
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("commit show", g)
		var repo string
		fs.StringVar(&repo, "repo", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		sha, err := one(pos, "<SHA>")
		if err != nil {
			return err
		}
		sha = strings.ToLower(strings.TrimSpace(sha))
		if !model.ValidGitSHAPrefix(sha) {
			return usageErrorf("<SHA> 는 7~40자 소문자 16진수여야 합니다.")
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.LookupCommit(ctx, sha, repo)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderCommitLookup)
	},
}

func spanCommitTotal(sp model.WorkSpan) int {
	total := 0
	for _, r := range sp.GitRanges {
		total += r.CommitCount
	}
	return total
}

func (a *App) renderWorkSpan(w io.Writer, resp *client.Response) error {
	sp, err := decode[model.WorkSpan](resp)
	if err != nil {
		return err
	}
	status := "active"
	if !sp.Active {
		status = deref(sp.Outcome, "ended")
	}
	pairs := [][2]string{
		{"id", strconv.FormatInt(sp.ID, 10)},
		{"issue", sp.Issue},
		{"session", sp.Actor + "/" + sp.SessionID},
		{"client_host", sp.ClientHost},
		{"model", deref(sp.Model, "-")},
		{"status", status},
		{"started", formatTime(sp.StartedAt, a.Location)},
		{"ended", formatTimePtr(sp.EndedAt, a.Location)},
		{"summary", deref(sp.Summary, "-")},
	}
	fields(w, pairs)
	if len(sp.GitRanges) > 0 {
		fmt.Fprintln(w)
		rows := make([][]string, 0, len(sp.GitRanges))
		for _, r := range sp.GitRanges {
			head := "-"
			if r.HeadSHA != nil {
				head = shortSHA(*r.HeadSHA)
			}
			integ := "-"
			if r.IntegrationSHA != nil {
				integ = shortSHA(*r.IntegrationSHA)
			}
			rows = append(rows, []string{
				r.Kind, r.RepoID, r.Branch,
				shortSHA(r.BaseSHA) + ".." + head,
				integ, strconv.Itoa(r.CommitCount),
			})
		}
		(&table{header: []string{"KIND", "REPO", "BRANCH", "RANGE", "INTEGRATION", "COMMITS"}, rows: rows}).write(w, a.TermWidth)
	}
	return nil
}

func (a *App) renderWorkSpanGitRange(w io.Writer, resp *client.Response) error {
	r, err := decode[model.WorkSpanGitRange](resp)
	if err != nil {
		return err
	}
	head := "-"
	if r.HeadSHA != nil {
		head = *r.HeadSHA
	}
	integ := "-"
	if r.IntegrationSHA != nil {
		integ = *r.IntegrationSHA
	}
	fields(w, [][2]string{
		{"id", strconv.FormatInt(r.ID, 10)},
		{"span_id", strconv.FormatInt(r.SpanID, 10)},
		{"kind", r.Kind},
		{"repo_id", r.RepoID},
		{"branch", r.Branch},
		{"base_sha", r.BaseSHA},
		{"head_sha", head},
		{"integration_sha", integ},
		{"commit_count", strconv.Itoa(r.CommitCount)},
		{"recorded_at", formatTime(r.RecordedAt, a.Location)},
	})
	return nil
}

func (a *App) renderWorkSpanList(w io.Writer, resp *client.Response) error {
	l, err := decode[listOf[model.WorkSpan]](resp)
	if err != nil {
		return err
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "작업 구간이 없습니다.")
		return nil
	}
	rows := make([][]string, 0, len(l.Items))
	for _, sp := range l.Items {
		status := "active"
		if !sp.Active {
			status = deref(sp.Outcome, "ended")
		}
		rows = append(rows, []string{
			strconv.FormatInt(sp.ID, 10),
			sp.Issue,
			sp.Actor + "/" + sp.SessionID,
			deref(sp.Model, "-"),
			status,
			strconv.Itoa(len(sp.GitRanges)),
			strconv.Itoa(spanCommitTotal(sp)),
			formatTime(sp.StartedAt, a.Location),
		})
	}
	(&table{header: []string{"ID", "ISSUE", "SESSION", "MODEL", "STATUS", "RANGES", "COMMITS", "STARTED"}, rows: rows}).write(w, a.TermWidth)
	return nil
}

func (a *App) renderCommitLookup(w io.Writer, resp *client.Response) error {
	res, err := decode[struct {
		SHA   string                    `json:"sha"`
		Items []model.CommitAttribution `json:"items"`
		Total int                       `json:"total"`
	}](resp)
	if err != nil {
		return err
	}
	if len(res.Items) == 0 {
		fmt.Fprintln(w, "일치하는 커밋이 없습니다.")
		return nil
	}
	rows := make([][]string, 0, len(res.Items))
	for _, it := range res.Items {
		rows = append(rows, []string{
			shortSHA(it.SHA),
			it.Issue,
			deref(it.EpicKey, "-"),
			strconv.FormatInt(it.SpanID, 10),
			it.Actor + "/" + it.SessionID,
			deref(it.Model, "-"),
			it.RepoID,
			it.Branch,
			it.MatchedBy,
			it.Subject,
		})
	}
	(&table{header: []string{"SHA", "ISSUE", "EPIC", "SPAN", "SESSION", "MODEL", "REPO", "BRANCH", "MATCH", "SUBJECT"}, rows: rows}).write(w, a.TermWidth)
	return nil
}

// printEpicSpanSummary appends a work span rollup summary below `agb epic get`
// in table mode. Errors (including 501 on SQLite) are silently ignored.
func (a *App) printEpicSpanSummary(ctx context.Context, c *client.Client, epicKey string) {
	resp, err := c.ListEpicSpans(ctx, epicKey, client.Page{Limit: 200})
	if err != nil {
		return
	}
	list, err := decode[listOf[model.WorkSpan]](resp)
	if err != nil || list.Total == 0 {
		return
	}
	activeCount := 0
	commitTotal := 0
	for _, sp := range list.Items {
		if sp.Active {
			activeCount++
		}
		commitTotal += spanCommitTotal(sp)
	}
	fmt.Fprintln(a.Stdout)
	fields(a.Stdout, [][2]string{
		{"work_span_count", fmt.Sprintf("%d (active: %d)", list.Total, activeCount)},
		{"git_commit_count", strconv.Itoa(commitTotal)},
	})
}

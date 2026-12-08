package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

// listOf is the list envelope of the API.
type listOf[T any] struct {
	Items  []T `json:"items"`
	Total  int `json:"total"`
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

func decode[T any](resp *client.Response) (T, error) {
	var v T
	if err := resp.Decode(&v); err != nil {
		return v, fmt.Errorf("응답을 해석하지 못했습니다: %w", err)
	}
	return v, nil
}

// searchOf is the answer of the unified search: the hits and the state of the
// search by meaning (ok, disabled or failed).
type searchOf struct {
	listOf[model.SearchHit]
	Semantic string `json:"semantic"`
}

// semanticNotice tells that the search by meaning failed and the keywords
// answered alone. The line says that the records may exist, so a short or
// empty list is not read as no records. It says nothing for the other states.
func semanticNotice(w io.Writer, semantic string) {
	if semantic == "failed" {
		fmt.Fprintln(w, "의미 검색이 실패해 키워드로만 찾았습니다. 결과가 적거나 없어도 기록이 없다는 뜻은 아닙니다. 잠시 뒤 다시 찾아보세요.")
	}
}

// footer notes when a list shows only part of the total.
func footer(w io.Writer, shown, total, offset int) {
	if total > shown || offset > 0 {
		fmt.Fprintf(w, "%d건 중 %d건 표시 (offset %d)\n", total, shown, offset)
	}
}

// addDecisionColumn ends tb with a DECISION column when some row has a
// decision question. Row i of tb is the one for questions[i]. As the last
// column, a long question is cut to the terminal width by the table.
func addDecisionColumn(tb *table, questions []*string) {
	shown := false
	for _, q := range questions {
		shown = shown || q != nil
	}
	if !shown {
		return
	}
	tb.header = append(tb.header, "DECISION")
	for i, q := range questions {
		tb.rows[i] = append(tb.rows[i], deref(q, "-"))
	}
}

func (a *App) baseIssueTable(items []model.IssueSummary) (*table, []*string) {
	snippet, milestone, dormant := false, false, false
	for _, it := range items {
		if it.Dormant {
			dormant = true
		}
		if it.Snippet != nil {
			snippet = true
		}
		if it.MilestoneName != nil {
			milestone = true
		}
	}
	tb := &table{header: []string{"KEY", "STATUS", "PRI", "TYPE", "LABELS"}}
	if milestone {
		tb.header = append(tb.header, "MILESTONE")
	}
	tb.header = append(tb.header, "UPDATED")
	if dormant {
		tb.header = append(tb.header, "DORMANT")
	}
	tb.header = append(tb.header, "TITLE")
	if snippet {
		tb.header = append(tb.header, "SNIPPET")
	}
	questions := make([]*string, 0, len(items))
	for _, it := range items {
		row := []string{it.Key, string(it.Status), string(it.Priority), string(it.Type), joinOr(it.Labels, "-")}
		if milestone {
			row = append(row, deref(it.MilestoneName, "-"))
		}
		row = append(row, formatTime(it.UpdatedAt, a.Location))
		if dormant {
			row = append(row, map[bool]string{true: "dormant", false: "-"}[it.Dormant])
		}
		row = append(row, it.Title)
		if snippet {
			row = append(row, deref(it.Snippet, ""))
		}
		tb.add(row...)
		questions = append(questions, it.DecisionNeeded)
	}
	return tb, questions
}

// issueTable lists issues. The MILESTONE column appears only when some issue
// has a milestone, the SNIPPET column only for search results and the
// DECISION column only when some issue asks for a decision.
func (a *App) issueTable(items []model.IssueSummary) *table {
	tb, questions := a.baseIssueTable(items)
	addDecisionColumn(tb, questions)
	return tb
}

func waitingSessionsText(sessions []model.Session) string {
	if len(sessions) == 0 {
		return "-"
	}
	parts := make([]string, len(sessions))
	for i, s := range sessions {
		parts[i] = s.Actor + "/" + s.SessionID
	}
	return strings.Join(parts, ", ")
}

func (a *App) decisionsTable(items []model.DecisionItem) *table {
	summaries := make([]model.IssueSummary, len(items))
	for i, it := range items {
		summaries[i] = it.IssueSummary
	}
	tb, questions := a.baseIssueTable(summaries)
	tb.header = append(tb.header, "WAITING")
	for i, it := range items {
		tb.rows[i] = append(tb.rows[i], waitingSessionsText(it.WaitingSessions))
	}
	addDecisionColumn(tb, questions)
	return tb
}

func (a *App) renderIssueList(w io.Writer, resp *client.Response) error {
	l, err := decode[listOf[model.IssueSummary]](resp)
	if err != nil {
		return err
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "이슈가 없습니다.")
		return nil
	}
	a.issueTable(l.Items).write(w, a.TermWidth)
	footer(w, len(l.Items), l.Total, l.Offset)
	return nil
}

// formatSessionSummary renders a SessionSummary as
// "<actor>/<session_id> (<host>, user:<user_id>, role:<role>, stale)".
func formatSessionSummary(s *model.SessionSummary) string {
	if s == nil {
		return "-"
	}
	base := s.Actor + "/" + s.SessionID
	var extra []string
	if s.Host != "" {
		extra = append(extra, s.Host)
	}
	if s.UserID != nil && *s.UserID != "" {
		extra = append(extra, "user:"+*s.UserID)
	}
	if s.Role != nil && *s.Role != "" {
		extra = append(extra, "role:"+*s.Role)
	}
	if s.Stale {
		extra = append(extra, "stale")
	}
	if len(extra) == 0 {
		return base
	}
	return base + " (" + strings.Join(extra, ", ") + ")"
}

// appendSessionField appends a labeled SessionSummary line when s is non-nil.
func appendSessionField(pairs [][2]string, label string, s *model.SessionSummary) [][2]string {
	if s == nil {
		return pairs
	}
	return append(pairs, [2]string{label, formatSessionSummary(s)})
}

func (a *App) renderIssue(w io.Writer, resp *client.Response) error {
	i, err := decode[model.Issue](resp)
	if err != nil {
		return err
	}
	pairs := [][2]string{
		{"key", i.Key},
		{"title", i.Title},
		{"project", i.Project},
		{"type", string(i.Type)},
		{"status", string(i.Status)},
		{"status_reason", deref(i.StatusReason, "-")},
		{"verification", a.verificationText(i.VerificationState, i.VerifiedAt, i.VerifiedBy)},
		{"priority", string(i.Priority)},
		{"labels", joinOr(i.Labels, "-")},
		{"parent", deref(i.Parent, "-")},
		{"depends_on", joinOr(i.DependsOn, "-")},
		{"refs", joinOr(i.Refs, "-")},
		{"recheck_condition", deref(i.RecheckCondition, "-")},
	}
	if i.VerificationNote != nil {
		pairs = append(pairs, [2]string{"verification_note", *i.VerificationNote})
	}
	if i.DecisionNeeded != nil {
		pairs = append(pairs, [2]string{"결정 필요", *i.DecisionNeeded})
	}
	pairs = append(pairs, [][2]string{
		{"topic", topicText(i.Topic, i.TopicPath)},
		{"milestone", milestoneText(i.Milestone, i.MilestoneName)},
		{"version", strconv.FormatInt(i.Version, 10)},
		{"created", formatTime(i.CreatedAt, a.Location) + " (" + i.CreatedBy + ")"},
		{"updated", formatTime(i.UpdatedAt, a.Location) + " (" + i.UpdatedBy + ")"},
		{"status_changed", formatTime(i.StatusChangedAt, a.Location) + " (" + i.StatusChangedBy + ")"},
		{"closed", formatTimePtr(i.ClosedAt, a.Location)},
	}...)
	pairs = appendSessionField(pairs, "created_session", i.CreatedSession)
	pairs = appendSessionField(pairs, "updated_session", i.UpdatedSession)
	pairs = appendSessionField(pairs, "claimed_session", i.ClaimedSession)
	pairs = appendSessionField(pairs, "last_worked_session", i.LastWorkedSession)
	pairs = appendSessionField(pairs, "completed_session", i.CompletedSession)
	pairs = appendSessionField(pairs, "status_changed_session", i.StatusChangedSession)
	pairs = appendSessionField(pairs, "verified_session", i.VerifiedSession)
	if i.WorkSpanCount > 0 || i.GitCommitCount > 0 {
		pairs = append(pairs,
			[2]string{"work_span_count", strconv.Itoa(i.WorkSpanCount)},
			[2]string{"git_commit_count", strconv.Itoa(i.GitCommitCount)},
		)
	}
	fields(w, pairs)
	if strings.TrimSpace(i.Body) != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, strings.TrimRight(i.Body, "\n"))
	}
	return nil
}

// topicText shows the topic path of an issue with its id, or "-".
func topicText(id *int64, path *string) string {
	if id == nil || path == nil {
		return "-"
	}
	return *path + " (" + strconv.FormatInt(*id, 10) + ")"
}

// milestoneText shows the milestone name of an issue with its id, or "-".
func milestoneText(id *int64, name *string) string {
	if id == nil || name == nil {
		return "-"
	}
	return *name + " (" + strconv.FormatInt(*id, 10) + ")"
}

// verificationText formats an issue's verification state, including the
// verification time and actor when verified.
func (a *App) verificationText(state model.VerificationState, at *model.Time, by *string) string {
	if state == "" {
		return string(model.VerificationNone)
	}
	if state != model.VerificationVerified || at == nil {
		return string(state)
	}
	if by == nil {
		return string(state) + " (" + formatTime(*at, a.Location) + ")"
	}
	return string(state) + " (" + formatTime(*at, a.Location) + ", " + *by + ")"
}

// rawString shows a JSON value compactly: strings without quotes, the
// rest as JSON. An absent value and null, such as the milestone of an issue
// that has none, show as "-".
func rawString(r json.RawMessage) string {
	if len(r) == 0 || string(r) == "null" {
		return "-"
	}
	var s string
	if json.Unmarshal(r, &s) == nil {
		return s
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, r); err != nil {
		return string(r)
	}
	return buf.String()
}

// describeActivity summarizes one record in a line.
func describeActivity(act model.Activity) string {
	switch act.Kind {
	case model.ActivityCommented:
		prefix := ""
		if act.CommentKind != nil {
			prefix = "[" + string(*act.CommentKind) + "] "
		}
		if act.Summary != nil {
			return prefix + *act.Summary
		}
		body := deref(act.Body, "")
		if i := strings.IndexByte(body, '\n'); i >= 0 {
			body = body[:i] + " …"
		}
		return prefix + body
	case model.ActivityCreated:
		if c, ok := act.Changes["title"]; ok {
			return "title: " + rawString(c.To)
		}
		return "created"
	}
	keys := make([]string, 0, len(act.Changes))
	for k := range act.Changes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		c := act.Changes[k]
		parts = append(parts, k+": "+rawString(c.From)+" → "+rawString(c.To))
	}
	return strings.Join(parts, "; ")
}

func (a *App) activityTable(items []model.Activity) *table {
	tb := &table{header: []string{"AT", "ACTOR", "KIND", "ISSUE", "DETAIL"}}
	for _, it := range items {
		tb.add(formatTime(it.At, a.Location), it.Actor, string(it.Kind), it.Issue, describeActivity(it))
	}
	return tb
}

func (a *App) renderIssueClaim(w io.Writer, resp *client.Response) error {
	c, err := decode[model.IssueClaim](resp)
	if err != nil {
		return err
	}
	pairs := [][2]string{
		{"key", c.Issue},
		{"actor", c.Actor},
		{"session_id", c.SessionID},
	}
	if c.ClientHost != nil && *c.ClientHost != "" {
		pairs = append(pairs, [2]string{"client_host", *c.ClientHost})
	}
	if c.UserID != nil && *c.UserID != "" {
		pairs = append(pairs, [2]string{"user_id", *c.UserID})
	}
	pairs = append(pairs,
		[2]string{"claimed_at", formatTime(c.ClaimedAt, a.Location)},
		[2]string{"active", strconv.FormatBool(c.Active)},
	)
	if c.ReleasedAt != nil {
		pairs = append(pairs,
			[2]string{"released_at", formatTimePtr(c.ReleasedAt, a.Location)},
			[2]string{"outcome", deref(c.Outcome, "-")},
			[2]string{"reason", deref(c.Reason, "-")},
		)
	}
	fields(w, pairs)
	return nil
}

func (a *App) renderIssueClaimList(w io.Writer, resp *client.Response) error {
	l, err := decode[listOf[model.IssueClaim]](resp)
	if err != nil {
		return err
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "점유 이력이 없습니다.")
		return nil
	}
	tb := &table{header: []string{"ID", "ACTOR", "SESSION", "ACTIVE", "CLAIMED_AT", "RELEASED_AT", "OUTCOME", "REASON"}}
	for _, c := range l.Items {
		tb.add(
			strconv.FormatInt(c.ID, 10),
			c.Actor,
			c.SessionID,
			strconv.FormatBool(c.Active),
			formatTime(c.ClaimedAt, a.Location),
			formatTimePtr(c.ReleasedAt, a.Location),
			deref(c.Outcome, "-"),
			deref(c.Reason, "-"),
		)
	}
	tb.write(w, a.TermWidth)
	footer(w, len(l.Items), l.Total, l.Offset)
	return nil
}

func (a *App) renderActivityList(w io.Writer, resp *client.Response) error {
	l, err := decode[listOf[model.Activity]](resp)
	if err != nil {
		return err
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "활동 기록이 없습니다.")
		return nil
	}
	a.activityTable(l.Items).write(w, a.TermWidth)
	footer(w, len(l.Items), l.Total, l.Offset)
	return nil
}

func (a *App) renderActivity(w io.Writer, resp *client.Response) error {
	act, err := decode[model.Activity](resp)
	if err != nil {
		return err
	}
	pairs := [][2]string{
		{"id", strconv.FormatInt(act.ID, 10)},
		{"issue", act.Issue},
		{"kind", string(act.Kind)},
		{"actor", act.Actor + " (" + act.SessionID + ", " + act.ClientHost + ")"},
		{"at", formatTime(act.At, a.Location)},
	}
	if act.UserID != nil && *act.UserID != "" {
		pairs = append(pairs, [2]string{"user_id", *act.UserID})
	}
	if act.Summary != nil {
		pairs = append(pairs, [2]string{"summary", *act.Summary})
	}
	if act.CommentKind != nil {
		pairs = append(pairs, [2]string{"comment_kind", string(*act.CommentKind)})
	}
	fields(w, pairs)
	if act.Body != nil {
		fmt.Fprintln(w)
		fmt.Fprintln(w, strings.TrimRight(*act.Body, "\n"))
	} else if len(act.Changes) > 0 {
		fmt.Fprintln(w, "changes:", describeActivity(act))
	}
	return nil
}

func (a *App) queueTable(items []model.QueueItem) *table {
	tb := &table{header: []string{"KEY", "PRI", "STATUS", "READY", "BLOCKED_BY", "TITLE"}}
	questions := make([]*string, 0, len(items))
	for _, it := range items {
		ready := "yes"
		if !it.Ready {
			ready = "no"
		}
		tb.add(it.Key, string(it.Priority), string(it.Status), ready, joinOr(it.BlockedBy, "-"), it.Title)
		questions = append(questions, it.DecisionNeeded)
	}
	addDecisionColumn(tb, questions)
	return tb
}

func (a *App) doingTable(items []model.DoingItem) *table {
	hasLastWorked := false
	for _, it := range items {
		if it.LastWorkedSession != nil {
			hasLastWorked = true
			break
		}
	}
	header := []string{"KEY", "PRI", "HOLDER"}
	if hasLastWorked {
		header = append(header, "LAST_WORKED")
	}
	header = append(header, "LAST_ACTIVE", "STALE", "TITLE")
	tb := &table{header: header}
	questions := make([]*string, 0, len(items))
	for _, it := range items {
		stale := "no"
		if it.Holder.Stale || (it.ClaimedSession != nil && it.ClaimedSession.Stale) {
			stale = "yes"
		}
		holder := it.Holder.Actor
		if it.ClaimedSession != nil {
			holder = formatSessionSummary(it.ClaimedSession)
		} else if it.Holder.SessionID != "" {
			holder = it.Holder.Actor + "/" + it.Holder.SessionID
		}
		row := []string{it.Key, string(it.Priority), holder}
		if hasLastWorked {
			row = append(row, formatSessionSummary(it.LastWorkedSession))
		}
		row = append(row, formatTime(it.Holder.LastActiveAt, a.Location), stale, it.Title)
		tb.add(row...)
		questions = append(questions, it.DecisionNeeded)
	}
	addDecisionColumn(tb, questions)
	return tb
}

func (a *App) renderQueue(w io.Writer, resp *client.Response) error {
	l, err := decode[listOf[model.QueueItem]](resp)
	if err != nil {
		return err
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "큐가 비어 있습니다.")
		return nil
	}
	a.queueTable(l.Items).write(w, a.TermWidth)
	footer(w, len(l.Items), l.Total, l.Offset)
	return nil
}

type boardColumn struct {
	Status model.IssueStatus    `json:"status"`
	Total  int                  `json:"total"`
	Issues []model.IssueSummary `json:"issues"`
}

type board struct {
	Project *string       `json:"project"`
	Columns []boardColumn `json:"columns"`
}

func (a *App) renderBoard(w io.Writer, resp *client.Response) error {
	b, err := decode[board](resp)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "project: %s\n", deref(b.Project, "(전체)"))
	for _, col := range b.Columns {
		fmt.Fprintf(w, "\n== %s (%d) ==\n", col.Status, col.Total)
		if len(col.Issues) == 0 {
			continue
		}
		tb := &table{header: []string{"KEY", "PRI", "TYPE", "LABELS", "TITLE"}}
		questions := make([]*string, 0, len(col.Issues))
		for _, it := range col.Issues {
			tb.add(it.Key, string(it.Priority), string(it.Type), joinOr(it.Labels, "-"), it.Title)
			questions = append(questions, it.DecisionNeeded)
		}
		addDecisionColumn(tb, questions)
		tb.write(w, a.TermWidth)
		if col.Total > len(col.Issues) {
			fmt.Fprintf(w, "… 외 %d건\n", col.Total-len(col.Issues))
		}
	}
	return nil
}

type labelCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

func (a *App) renderLabels(w io.Writer, resp *client.Response) error {
	l, err := decode[struct {
		Items []labelCount `json:"items"`
	}](resp)
	if err != nil {
		return err
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "라벨이 없습니다.")
		return nil
	}
	tb := &table{header: []string{"LABEL", "COUNT"}}
	for _, it := range l.Items {
		tb.add(it.Label, strconv.Itoa(it.Count))
	}
	tb.write(w, a.TermWidth)
	return nil
}

func (a *App) renderProjectList(w io.Writer, resp *client.Response) error {
	l, err := decode[listOf[model.Project]](resp)
	if err != nil {
		return err
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "프로젝트가 없습니다.")
		return nil
	}
	tb := &table{header: []string{"KEY", "STATUS", "UPDATED", "NAME"}}
	for _, p := range l.Items {
		tb.add(p.Key, string(p.Status), formatTime(p.UpdatedAt, a.Location), p.Name)
	}
	tb.write(w, a.TermWidth)
	footer(w, len(l.Items), l.Total, l.Offset)
	return nil
}

func (a *App) projectFields(p model.Project) [][2]string {
	pairs := [][2]string{
		{"key", p.Key},
		{"name", p.Name},
		{"status", string(p.Status)},
		{"created", formatTime(p.CreatedAt, a.Location) + " (" + p.CreatedBy + ")"},
		{"updated", formatTime(p.UpdatedAt, a.Location) + " (" + p.UpdatedBy + ")"},
	}
	pairs = appendSessionField(pairs, "created_session", p.CreatedSession)
	pairs = appendSessionField(pairs, "updated_session", p.UpdatedSession)
	return pairs
}

func (a *App) renderProject(w io.Writer, resp *client.Response) error {
	p, err := decode[model.Project](resp)
	if err != nil {
		return err
	}
	fields(w, a.projectFields(p))
	return nil
}

type section[T any] struct {
	Total int `json:"total"`
	Items []T `json:"items"`
}

type overview struct {
	Project     model.Project `json:"project"`
	GeneratedAt model.Time    `json:"generated_at"`
	Counts      struct {
		Total      int                       `json:"total"`
		Open       int                       `json:"open"`
		ByStatus   map[model.IssueStatus]int `json:"by_status"`
		ByType     map[model.IssueType]int   `json:"by_type"`
		ByPriority map[model.Priority]int    `json:"by_priority"`
	} `json:"counts"`
	Doing          section[model.DoingItem]    `json:"doing"`
	Review         section[model.IssueSummary] `json:"review"`
	Blocked        section[model.QueueItem]    `json:"blocked"`
	Decisions      section[model.DecisionItem] `json:"decisions"`
	Next           section[model.QueueItem]    `json:"next"`
	Unverified     section[model.IssueSummary] `json:"unverified"`
	RecentActivity section[model.Activity]     `json:"recent_activity"`
}

func counts[K ~string](order []K, m map[K]int) string {
	parts := make([]string, 0, len(order))
	for _, k := range order {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func (a *App) renderOverview(w io.Writer, resp *client.Response) error {
	o, err := decode[overview](resp)
	if err != nil {
		return err
	}
	fields(w, append(a.projectFields(o.Project), [][2]string{
		{"generated_at", formatTime(o.GeneratedAt, a.Location)},
		{"issues", fmt.Sprintf("total %d, open %d", o.Counts.Total, o.Counts.Open)},
		{"by_status", counts(model.IssueStatuses, o.Counts.ByStatus)},
		{"by_type", counts(model.IssueTypes, o.Counts.ByType)},
		{"by_priority", counts(model.Priorities, o.Counts.ByPriority)},
	}...))
	issues := func(name string, s section[model.IssueSummary]) {
		fmt.Fprintf(w, "\n== %s (%d) ==\n", name, s.Total)
		if len(s.Items) > 0 {
			a.issueTable(s.Items).write(w, a.TermWidth)
		}
	}
	queue := func(name string, s section[model.QueueItem]) {
		fmt.Fprintf(w, "\n== %s (%d) ==\n", name, s.Total)
		if len(s.Items) > 0 {
			a.queueTable(s.Items).write(w, a.TermWidth)
		}
	}
	fmt.Fprintf(w, "\n== doing (%d) ==\n", o.Doing.Total)
	if len(o.Doing.Items) > 0 {
		a.doingTable(o.Doing.Items).write(w, a.TermWidth)
	}
	issues("review", o.Review)
	queue("blocked", o.Blocked)
	fmt.Fprintf(w, "\n== decisions (%d) ==\n", o.Decisions.Total)
	if len(o.Decisions.Items) > 0 {
		a.decisionsTable(o.Decisions.Items).write(w, a.TermWidth)
	}
	queue("next", o.Next)
	issues("unverified", o.Unverified)
	fmt.Fprintf(w, "\n== recent_activity (%d) ==\n", o.RecentActivity.Total)
	if len(o.RecentActivity.Items) > 0 {
		a.activityTable(o.RecentActivity.Items).write(w, a.TermWidth)
	}
	return nil
}

func (a *App) renderHealth(w io.Writer, resp *client.Response) error {
	h, err := decode[client.Health](resp)
	if err != nil {
		return err
	}
	fields(w, [][2]string{{"status", h.Status}, {"version", h.Version}, {"api_version", strconv.Itoa(h.APIVersion)}})
	return nil
}

func (a *App) renderActor(w io.Writer, resp *client.Response) error {
	act, err := decode[model.Actor](resp)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s (%s)\n", act.ID, act.Kind)
	return nil
}

func (a *App) renderActors(w io.Writer, resp *client.Response) error {
	l, err := decode[struct {
		Items []model.Actor `json:"items"`
	}](resp)
	if err != nil {
		return err
	}
	tb := &table{header: []string{"ID", "KIND", "ACTIVE", "UPDATED"}}
	for _, it := range l.Items {
		updated := "-"
		if it.UpdatedAt != nil {
			updated = formatTime(*it.UpdatedAt, a.Location)
			if it.UpdatedBy != nil && *it.UpdatedBy != "" {
				updated += " (" + *it.UpdatedBy + ")"
			}
		}
		tb.add(it.ID, string(it.Kind), strconv.FormatBool(it.Active), updated)
	}
	tb.write(w, a.TermWidth)
	return nil
}

type agenda struct {
	GeneratedAt model.Time `json:"generated_at"`
	Projects    []struct {
		Project  model.Project `json:"project"`
		Dormant  int           `json:"dormant"`
		UserTurn struct {
			Review          section[model.IssueSummary] `json:"review"`
			Decisions       section[model.DecisionItem] `json:"decisions"`
			Unverified      section[model.IssueSummary] `json:"unverified"`
			Tasks           section[model.IssueSummary] `json:"tasks"`
			WaitingSessions section[model.Session]      `json:"waiting_sessions"`
		} `json:"user_turn"`
		Agent struct {
			Doing section[model.DoingItem] `json:"doing"`
			Next  section[model.QueueItem] `json:"next"`
		} `json:"agent"`
		Waiting struct {
			Blocked  section[model.QueueItem]    `json:"blocked"`
			External section[model.IssueSummary] `json:"external"`
		} `json:"waiting"`
	} `json:"projects"`
}

// renderAgenda prints each project in three groups: the user's turn, the
// agents' work and what waits. Empty lists print only their heading counts.
func (a *App) renderAgenda(w io.Writer, resp *client.Response) error {
	ag, err := decode[agenda](resp)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "generated_at: %s\n", formatTime(ag.GeneratedAt, a.Location))
	for _, p := range ag.Projects {
		u, g, wt := p.UserTurn, p.Agent, p.Waiting
		fmt.Fprintf(w, "\n### %s (%s)\n", p.Project.Key, p.Project.Name)
		fmt.Fprintf(w, "\n== 사용자 차례: 검토 %d, 결정 필요 %d, 검증 필요 %d, 사용자 할 일 %d, 대기 세션 %d ==\n", u.Review.Total, u.Decisions.Total, u.Unverified.Total, u.Tasks.Total, u.WaitingSessions.Total)
		if len(u.Review.Items) > 0 {
			a.issueTable(u.Review.Items).write(w, a.TermWidth)
		}
		if len(u.Decisions.Items) > 0 {
			a.decisionsTable(u.Decisions.Items).write(w, a.TermWidth)
		}
		for _, s := range []section[model.IssueSummary]{u.Unverified, u.Tasks} {
			if len(s.Items) > 0 {
				a.issueTable(s.Items).write(w, a.TermWidth)
			}
		}
		if len(u.WaitingSessions.Items) > 0 {
			a.waitingSessionsTable(u.WaitingSessions.Items).write(w, a.TermWidth)
		}
		fmt.Fprintf(w, "\n== 에이전트: 진행 중 %d, 다음 할 일 %d ==\n", g.Doing.Total, g.Next.Total)
		if len(g.Doing.Items) > 0 {
			a.doingTable(g.Doing.Items).write(w, a.TermWidth)
		}
		if len(g.Next.Items) > 0 {
			a.queueTable(g.Next.Items).write(w, a.TermWidth)
		}
		fmt.Fprintf(w, "\n== 대기: 막힘 %d, 외부 %d ==\n", wt.Blocked.Total, wt.External.Total)
		if len(wt.Blocked.Items) > 0 {
			a.queueTable(wt.Blocked.Items).write(w, a.TermWidth)
		}
		if len(wt.External.Items) > 0 {
			a.issueTable(wt.External.Items).write(w, a.TermWidth)
		}
		if p.Dormant > 0 {
			fmt.Fprintf(w, "\n== 오래됨: %d ==\n", p.Dormant)
		}
	}
	return nil
}

func (a *App) waitingSessionsTable(items []model.Session) *table {
	tb := &table{header: []string{"ACTOR", "SESSION", "STATE", "ISSUE", "STATE_AT", "CONFLICTS", "REASON"}}
	for _, s := range items {
		tb.add(s.Actor, s.SessionID, deref(s.State, "-"), deref(s.Issue, "-"), formatTimePtr(s.StateAt, a.Location), conflictCountText(s.LocationConflicts), deref(s.StateReason, "-"))
	}
	return tb
}

func (a *App) renderStats(w io.Writer, resp *client.Response) error {
	s, err := decode[struct {
		StartedAt string `json:"started_at"`
		DBBytes   int64  `json:"db_bytes"`
		Routes    []struct {
			Method   string  `json:"method"`
			Route    string  `json:"route"`
			Requests int64   `json:"requests"`
			Errors   int64   `json:"errors"`
			TotalMS  float64 `json:"total_ms"`
			MaxMS    float64 `json:"max_ms"`
		} `json:"routes"`
		Streams []struct {
			Method   string  `json:"method"`
			Route    string  `json:"route"`
			Requests int64   `json:"requests"`
			Errors   int64   `json:"errors"`
			Active   int64   `json:"active"`
			TotalMS  float64 `json:"total_ms"`
			MaxMS    float64 `json:"max_ms"`
		} `json:"streams"`
	}](resp)
	if err != nil {
		return err
	}
	fields(w, [][2]string{{"started_at", s.StartedAt}, {"db_bytes", strconv.FormatInt(s.DBBytes, 10)}})
	if len(s.Routes) > 0 {
		fmt.Fprintln(w)
		tb := &table{header: []string{"METHOD", "ROUTE", "REQUESTS", "ERRORS", "AVG_MS", "MAX_MS"}}
		for _, r := range s.Routes {
			tb.add(r.Method, r.Route, strconv.FormatInt(r.Requests, 10), strconv.FormatInt(r.Errors, 10),
				strconv.FormatFloat(r.TotalMS/float64(r.Requests), 'f', 1, 64), strconv.FormatFloat(r.MaxMS, 'f', -1, 64))
		}
		tb.write(w, a.TermWidth)
	}
	if len(s.Streams) > 0 {
		fmt.Fprintln(w)
		stb := &table{header: []string{"METHOD", "STREAM", "ACTIVE", "REQUESTS", "ERRORS", "AVG_MS", "MAX_MS"}}
		for _, st := range s.Streams {
			avg := "0.0"
			if st.Requests > 0 {
				avg = strconv.FormatFloat(st.TotalMS/float64(st.Requests), 'f', 1, 64)
			}
			stb.add(st.Method, st.Route, strconv.FormatInt(st.Active, 10), strconv.FormatInt(st.Requests, 10),
				strconv.FormatInt(st.Errors, 10), avg, strconv.FormatFloat(st.MaxMS, 'f', -1, 64))
		}
		stb.write(w, a.TermWidth)
	}
	return nil
}

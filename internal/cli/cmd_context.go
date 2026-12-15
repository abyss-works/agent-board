package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

// renderPretty writes a response body as indented JSON, for the commands whose
// result has no table form.
func renderPretty(w io.Writer, resp *client.Response) error {
	var buf bytes.Buffer
	if err := json.Indent(&buf, resp.Body, "", "  "); err != nil {
		_, err = w.Write(resp.Body)
		return err
	}
	buf.WriteByte('\n')
	_, err := w.Write(buf.Bytes())
	return err
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// --- context ---

type contextNeighbor struct {
	Direction string `json:"direction"`
	Kind      string `json:"kind"`
	NodeType  string `json:"node_type"`
	Key       string `json:"key_or_name"`
	Title     string `json:"title"`
	Hop       int    `json:"hop"`
}

type contextItem struct {
	NodeType     string            `json:"node_type"`
	Project      string            `json:"project"`
	Key          string            `json:"key_or_name"`
	Kind         string            `json:"kind"`
	Title        string            `json:"title"`
	Score        float64           `json:"score"`
	Summary      string            `json:"summary"`
	Content      string            `json:"content"`
	SupersededBy *contextNeighbor  `json:"superseded_by"`
	Neighbors    []contextNeighbor `json:"neighbors"`
}

type contextResult struct {
	CutoffApplied bool          `json:"cutoff_applied"`
	ScoreGap12    float64       `json:"score_gap_1_2"`
	Reranked      bool          `json:"reranked"`
	FallbackUsed  bool          `json:"fallback_used"`
	FallbackMode  string        `json:"fallback_mode"`
	Items         []contextItem `json:"items"`
}

func checkPersonalScopeUser(c *client.Client, project string, includePersonal bool) error {
	needsUser := includePersonal
	for _, p := range splitCSV(project) {
		if model.IsPersonalScopeAlias(p) {
			needsUser = true
			break
		}
	}
	if needsUser && strings.TrimSpace(c.User) == "" {
		return usageErrorf("personal 스코프 또는 --include-personal 사용 시 --user <ID>(또는 AGB_USER)가 필요합니다.")
	}
	return nil
}

var contextCmd = &command{
	name: "context", summary: "질문 하나로 관련 문서·이슈와 연결된 이웃을 한 번에 조회 (하이브리드 검색 + 리랭크)",
	usage: `사용법: agb context <질문...> [옵션]

키워드(PGroonga)와 의미(벡터) 검색을 합쳐 순위를 매기고, 상위 항목의 본문과 연결된 이웃(양방향, 확정된 간선)을
한 번의 호출로 돌려줍니다. 상위 1위와 2위의 점수 차가 하한 이상이면 1위만 돌려줍니다(cutoff_applied).
리랭커가 실패하면 순위 합산(RRF)으로 대신하고 fallback_mode 에 그 사실을 적습니다.

옵션:
  --project, -p <P>       프로젝트 키 또는 personal(--user 필수). 없으면 개인 스코프를 제외한 모든 프로젝트
  --include-personal      개인 지식 베이스(personal)를 검색에 포함합니다(--user 필수, 기본 false)
  --include-global        전역 프로젝트 문서를 결과에 포함합니다(-p personal 기본 false)
  --no-global             전역 프로젝트 문서를 결과에서 뺍니다
  --type <T>              issue, activity, spec, record. 쉼표 OR
  --max-results <N>       1~10. 기본 3
  --cutoff <F>            0~1. 자동 컷오프 점수 차 하한. 서버 기본 0.15
  --expand-hops <N>       0~2. 이웃 본문을 함께 받을 단계. 기본 0(요약만 1단계)
  --include-archived      아카이브 문서도 찾습니다
  --include-superseded    대체된 문서도 찾고, 대체한 최신 문서를 superseded_by 로 알려 줍니다
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("context", g)
		var project, types string
		var maxResults, hops int
		var cutoff float64
		var includePersonal, includeGlobal, noGlobal, archived, superseded bool
		fs.StringVar(&project, "project", "", "")
		fs.StringVar(&project, "p", "", "")
		fs.BoolVar(&includePersonal, "include-personal", false, "")
		fs.BoolVar(&includeGlobal, "include-global", false, "")
		fs.BoolVar(&noGlobal, "no-global", false, "")
		fs.StringVar(&types, "type", "", "")
		fs.IntVar(&maxResults, "max-results", 0, "")
		fs.Float64Var(&cutoff, "cutoff", 0, "")
		fs.IntVar(&hops, "expand-hops", 0, "")
		fs.BoolVar(&archived, "include-archived", false, "")
		fs.BoolVar(&superseded, "include-superseded", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return usageErrorf("질문이 필요합니다.")
		}
		req := map[string]any{"query": strings.Join(pos, " ")}
		if project != "" {
			req["project"] = project
		}
		if includePersonal {
			req["include_personal"] = true
		}
		if noGlobal {
			req["include_global"] = false
		} else if isSet(fs, "include-global") {
			req["include_global"] = includeGlobal
		}
		if t := splitCSV(types); len(t) > 0 {
			req["source_types"] = t
		}
		if maxResults != 0 {
			req["max_results"] = maxResults
		}
		if isSet(fs, "cutoff") {
			req["confidence_cutoff"] = cutoff
		}
		if hops != 0 {
			req["expand_hops"] = hops
		}
		if archived {
			req["include_archived"] = true
		}
		if superseded {
			req["include_superseded"] = true
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if err := checkPersonalScopeUser(c, project, includePersonal); err != nil {
			return err
		}
		resp, err := c.ContextQuery(ctx, req)
		if err != nil {
			return err
		}
		return a.emit(g, resp, renderContext)
	},
}

func renderContext(w io.Writer, resp *client.Response) error {
	r, err := decode[contextResult](resp)
	if err != nil {
		return err
	}
	if len(r.Items) == 0 {
		fmt.Fprintln(w, "관련 항목이 없습니다.")
		return nil
	}
	for i, it := range r.Items {
		fmt.Fprintf(w, "[%d] %s %s/%s  (%s, score %.3f)\n    %s\n", i+1, it.NodeType, it.Project, it.Key, it.Kind, it.Score, it.Title)
		if it.Summary != "" {
			fmt.Fprintf(w, "    요약: %s\n", strings.Join(strings.Fields(it.Summary), " "))
		}
		if it.SupersededBy != nil {
			fmt.Fprintf(w, "    대체됨 → %s %s  %s\n", it.SupersededBy.NodeType, it.SupersededBy.Key, it.SupersededBy.Title)
		}
		for _, n := range it.Neighbors {
			arrow := "→"
			if n.Direction == "inbound" {
				arrow = "←"
			}
			fmt.Fprintf(w, "    %s %s %s %s  %s\n", arrow, n.Kind, n.NodeType, n.Key, n.Title)
		}
		if it.Content != "" {
			fmt.Fprintf(w, "\n%s\n\n", it.Content)
		}
	}
	if r.CutoffApplied {
		fmt.Fprintf(w, "확신도 컷오프: 1위와 2위의 점수 차 %.3f, 상위 1건만 반환했습니다.\n", r.ScoreGap12)
	}
	if r.FallbackUsed {
		fmt.Fprintf(w, "알림: 일부 단계가 실패해 %s 경로로 대신했습니다.\n", r.FallbackMode)
	}
	return nil
}

// --- ready ---

type readyIssue struct {
	Key         string  `json:"key"`
	Title       string  `json:"title"`
	Type        string  `json:"type"`
	Status      string  `json:"status"`
	Priority    string  `json:"priority"`
	EpicKey     *string `json:"epic_key"`
	MilestoneID *int64  `json:"milestone_id"`
	ClaimedBy   *string `json:"claimed_by"`
}

type readyList struct {
	Items  []readyIssue `json:"items"`
	Total  int          `json:"total"`
	Offset int          `json:"offset"`
}

var readyCmd = &command{
	name: "ready", summary: "지금 착수할 수 있는 이슈 큐 (선행 이슈가 모두 끝난 것)",
	usage: `사용법: agb ready <PROJECT> [옵션]

선행 이슈(depends_on)가 모두 닫혔고 아직 아무도 잡지 않은 열린 이슈를 우선순위 순으로 보입니다.

옵션:
  --epic <KEY>            에픽 키로 거릅니다
  --label <L>             라벨로 거릅니다
  --milestone <ID>        마일스톤 ID로 거릅니다
  --include-claimed       다른 세션이 잡은 이슈도 보입니다
  --limit <N>             최대 100. 기본 20
  --offset <N>
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("ready", g)
		var epic, label string
		var milestone int64
		var claimed bool
		var limit, offset int
		fs.StringVar(&epic, "epic", "", "")
		fs.StringVar(&label, "label", "", "")
		fs.Int64Var(&milestone, "milestone", 0, "")
		fs.BoolVar(&claimed, "include-claimed", false, "")
		fs.IntVar(&limit, "limit", 0, "")
		fs.IntVar(&offset, "offset", 0, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		project, err := one(pos, "<PROJECT>")
		if err != nil {
			return err
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.Ready(ctx, project, epic, label, milestone, claimed, limit, offset)
		if err != nil {
			return err
		}
		return a.emit(g, resp, func(w io.Writer, resp *client.Response) error {
			l, err := decode[readyList](resp)
			if err != nil {
				return err
			}
			if len(l.Items) == 0 {
				fmt.Fprintln(w, "착수할 수 있는 이슈가 없습니다.")
				return nil
			}
			tb := &table{header: []string{"KEY", "PRI", "TYPE", "STATUS", "EPIC", "CLAIMED", "TITLE"}}
			for _, it := range l.Items {
				tb.add(it.Key, it.Priority, it.Type, it.Status, deref(it.EpicKey, "-"), deref(it.ClaimedBy, "-"), it.Title)
			}
			tb.write(w, a.TermWidth)
			footer(w, len(l.Items), l.Total, l.Offset)
			return nil
		})
	},
}

// --- edge ---

type edgeRow struct {
	ID         int64    `json:"id"`
	Project    string   `json:"project"`
	SourceType string   `json:"source_type"`
	SourceKey  string   `json:"source_key_or_name"`
	TargetType *string  `json:"target_type"`
	TargetKey  string   `json:"target_key_or_name"`
	Unresolved *string  `json:"unresolved_target_text"`
	Kind       string   `json:"kind"`
	Status     string   `json:"status"`
	Confidence *float64 `json:"confidence"`
	Evidence   *string  `json:"evidence"`
}

type edgeList struct {
	Items  []edgeRow `json:"items"`
	Total  int       `json:"total"`
	Offset int       `json:"offset"`
}

var edgeCmd = &command{name: "edge", summary: "그래프 간선 추가·후보 검토 (add, candidates, confirm, reject, remove)", subs: []*command{
	edgeAddCmd, edgeCandidatesCmd, edgeConfirmCmd, edgeRejectCmd, edgeRemoveCmd,
}}

type edgeNodeSpec struct {
	nodeType model.GraphNodeType
	id       int64
	key      string
}

func parseEdgeNodeArg(raw, defaultProject string) (edgeNodeSpec, error) {
	raw = strings.TrimSpace(raw)
	typeRaw, ref, ok := strings.Cut(raw, ":")
	if !ok || strings.TrimSpace(ref) == "" {
		return edgeNodeSpec{}, usageErrorf("노드는 <type>:<식별자> 형식이어야 합니다: %q (예: spec:DEMO/slug, record:DEMO/name, issue:DEMO-1, epic:E-1)", raw)
	}
	nt, ok := model.ParseGraphNodeType(strings.TrimSpace(typeRaw))
	if !ok {
		return edgeNodeSpec{}, usageErrorf("알 수 없는 노드 종류 %q입니다. spec, record, issue, epic 중 하나여야 합니다.", typeRaw)
	}
	ref = strings.TrimSpace(ref)
	if !strings.Contains(ref, "/") {
		if id, ok := parseID(ref); ok {
			return edgeNodeSpec{nodeType: nt, id: id}, nil
		}
	}
	if (nt == model.GraphNodeSpec || nt == model.GraphNodeRecord) && !strings.Contains(ref, "/") {
		if strings.TrimSpace(defaultProject) == "" {
			return edgeNodeSpec{}, usageErrorf("%s 노드는 %s:<PROJECT>/<이름> 형식이거나 --project 가 필요합니다: %q", nt, nt, raw)
		}
		ref = strings.TrimSpace(defaultProject) + "/" + ref
	}
	return edgeNodeSpec{nodeType: nt, key: ref}, nil
}

var edgeAddCmd = &command{
	name: "add", summary: "확정 그래프 간선 직접 추가",
	usage: `사용법: agb edge add <SOURCE> <KIND> <TARGET> [옵션]

확정(confirmed) 그래프 간선을 직접 추가합니다. 이미 같은 간선이 있으면 멱등하게 확정 상태를 유지합니다.

노드 형식:
  spec:<PROJECT>/<slug>     가변 스펙 문서 (--project 지정 시 spec:<slug> 가능, personal --user <ID> 지원)
  record:<PROJECT>/<name>   불변 기록 문서 (--project 지정 시 record:<name> 가능, personal --user <ID> 지원)
  issue:<KEY>               이슈 (예: issue:DEMO-1)
  epic:<KEY>                에픽 (예: epic:E-1)
  <type>:<ID>               숫자 노드 ID 직접 지정

간선 종류(<KIND>):
  supersedes, related, about, depends_on

옵션:
  --project, -p <KEY>       프로젝트 키 또는 personal(--user 필수). 생략 시 source 노드에서 자동 결정
  --evidence <TEXT>         근거 설명
  --confidence <F>          신뢰도 (0.0~1.0)
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("edge add", g)
		var project, evidence string
		var confidence float64
		fs.StringVar(&project, "project", "", "")
		fs.StringVar(&project, "p", "", "")
		fs.StringVar(&evidence, "evidence", "", "")
		fs.Float64Var(&confidence, "confidence", 0, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if len(pos) != 3 {
			return usageErrorf("<SOURCE> <KIND> <TARGET> 3개 인자가 필요합니다. 예: agb edge add spec:DEMO/auth supersedes record:DEMO/old.md")
		}
		src, err := parseEdgeNodeArg(pos[0], project)
		if err != nil {
			return err
		}
		kind, ok := model.ParseEdgeKind(strings.TrimSpace(pos[1]))
		if !ok {
			return usageErrorf("<KIND>는 supersedes, about, depends_on, related 중 하나여야 합니다: %q", pos[1])
		}
		dst, err := parseEdgeNodeArg(pos[2], project)
		if err != nil {
			return err
		}
		if isSet(fs, "confidence") && (confidence < 0 || confidence > 1) {
			return usageErrorf("--confidence 는 0.0~1.0 사이여야 합니다.")
		}
		req := map[string]any{
			"source_type": string(src.nodeType),
			"kind":        string(kind),
			"target_type": string(dst.nodeType),
		}
		if strings.TrimSpace(project) != "" {
			req["project"] = strings.TrimSpace(project)
		}
		if src.id > 0 {
			req["source_id"] = src.id
		} else {
			req["source_key"] = src.key
		}
		if dst.id > 0 {
			req["target_id"] = dst.id
		} else {
			req["target_key"] = dst.key
		}
		if isSet(fs, "confidence") {
			req["confidence"] = confidence
		}
		if strings.TrimSpace(evidence) != "" {
			req["evidence"] = evidence
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		personalEdge := model.IsPersonalScopeAlias(project)
		for _, k := range []string{src.key, dst.key} {
			if p, _, ok := strings.Cut(k, "/"); ok && model.IsPersonalScopeAlias(p) {
				personalEdge = true
				break
			}
		}
		if personalEdge {
			if err := checkPersonalScopeUser(c, "personal", false); err != nil {
				return err
			}
		}
		resp, err := c.CreateEdge(ctx, req)
		if err != nil {
			return err
		}
		return a.emit(g, resp, func(w io.Writer, resp *client.Response) error {
			e, err := decode[model.Edge](resp)
			if err != nil {
				return err
			}
			fmt.Fprintf(w, "간선 %d (%s): %s → %s [%s]\n", e.ID, e.Kind, pos[0], pos[2], e.Status)
			return nil
		})
	},
}

var edgeCandidatesCmd = &command{
	name: "candidates", summary: "확정을 기다리는 간선 후보 목록",
	usage: `사용법: agb edge candidates [--project <KEY>] [--kind <K>] [--limit <N>] [--offset <N>]

수집 단계가 제안한 간선(supersedes, about, depends_on, related) 중 아직 확정하거나 거절하지 않은 것을 보입니다.
확정한 간선만 조회 결과의 이웃과 대체 관계에 반영됩니다. agb edge confirm <ID> 또는 agb edge reject <ID> 로 결정합니다.
--project 에는 프로젝트 키 또는 personal(--user 필수)을 쓸 수 있습니다.
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("edge candidates", g)
		var project, kind string
		var limit, offset int
		fs.StringVar(&project, "project", "", "")
		fs.StringVar(&project, "p", "", "")
		fs.StringVar(&kind, "kind", "", "")
		fs.IntVar(&limit, "limit", 0, "")
		fs.IntVar(&offset, "offset", 0, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if err := checkPersonalScopeUser(c, project, false); err != nil {
			return err
		}
		resp, err := c.EdgeCandidates(ctx, project, kind, limit, offset)
		if err != nil {
			return err
		}
		return a.emit(g, resp, func(w io.Writer, resp *client.Response) error {
			l, err := decode[edgeList](resp)
			if err != nil {
				return err
			}
			if len(l.Items) == 0 {
				fmt.Fprintln(w, "검토할 간선 후보가 없습니다.")
				return nil
			}
			tb := &table{header: []string{"ID", "KIND", "FROM", "TO", "CONF", "EVIDENCE"}}
			for _, e := range l.Items {
				to := e.TargetKey
				if to == "" {
					to = deref(e.Unresolved, "-")
				}
				conf := "-"
				if e.Confidence != nil {
					conf = fmt.Sprintf("%.2f", *e.Confidence)
				}
				tb.add(strconv.FormatInt(e.ID, 10), e.Kind, e.SourceType+":"+e.SourceKey, to, conf,
					strings.Join(strings.Fields(deref(e.Evidence, "")), " "))
			}
			tb.write(w, a.TermWidth)
			footer(w, len(l.Items), l.Total, l.Offset)
			return nil
		})
	},
}

func edgeDecisionCmd(name, summary, action string) *command {
	return &command{
		name: name, summary: summary,
		usage: "사용법: agb edge " + name + " <ID>\n\n간선 후보를 " + summary + ". 이미 결정한 간선이면 409 입니다.\n",
		run: func(a *App, ctx context.Context, g *globals, args []string) error {
			pos, err := parseArgs(leafFlags("edge "+name, g), args)
			if err != nil {
				return err
			}
			id, err := edgeIDArg(pos)
			if err != nil {
				return err
			}
			c, err := a.client(g, true)
			if err != nil {
				return err
			}
			resp, err := c.DecideEdge(ctx, id, action)
			if err != nil {
				return err
			}
			return a.emit(g, resp, func(w io.Writer, resp *client.Response) error {
				e, err := decode[edgeRow](resp)
				if err != nil {
					return err
				}
				fmt.Fprintf(w, "간선 %d (%s): %s\n", e.ID, e.Kind, e.Status)
				return nil
			})
		},
	}
}

func edgeIDArg(pos []string) (int64, error) {
	raw, err := one(pos, "<ID>")
	if err != nil {
		return 0, err
	}
	id, ok := parseID(raw)
	if !ok {
		return 0, usageErrorf("<ID>는 간선 ID(숫자)여야 합니다: %q. agb edge candidates 로 확인하세요.", raw)
	}
	return id, nil
}

var (
	edgeConfirmCmd = edgeDecisionCmd("confirm", "확정", "confirm")
	edgeRejectCmd  = edgeDecisionCmd("reject", "거절", "reject")
)

var edgeRemoveCmd = &command{
	name: "remove", summary: "간선 제거",
	usage: "사용법: agb edge remove <ID>\n\n간선을 removed 상태로 바꿉니다. 이미 제거했으면 그대로 성공합니다.\n",
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		pos, err := parseArgs(leafFlags("edge remove", g), args)
		if err != nil {
			return err
		}
		id, err := edgeIDArg(pos)
		if err != nil {
			return err
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.RemoveEdge(ctx, id)
		if err != nil {
			return err
		}
		return a.emit(g, resp, renderPretty)
	},
}

// singleProjectArg resolves a single project key from either --project/-p or
// one positional argument.
func singleProjectArg(flagProject string, pos []string) (string, error) {
	if flagProject != "" {
		if strings.Contains(flagProject, ",") {
			return "", usageErrorf("프로젝트 하나만 받습니다: %s", flagProject)
		}
		if len(pos) > 1 {
			return "", usageErrorf("인자가 너무 많습니다: %s", strings.Join(pos[1:], " "))
		}
		if len(pos) == 1 && pos[0] != flagProject {
			return "", usageErrorf("프로젝트 키가 둘입니다: --project %s, 인자 %s. 하나만 주세요.", flagProject, pos[0])
		}
		return flagProject, nil
	}
	project, err := one(pos, "<PROJECT>")
	if err != nil {
		return "", err
	}
	if strings.Contains(project, ",") {
		return "", usageErrorf("프로젝트 하나만 받습니다: %s", project)
	}
	return project, nil
}

// --- spec and record ---

var specCmd = &command{name: "spec", summary: "가변 스펙 문서 목록·업서트·조회 (--wait 로 색인 완료까지 대기)", subs: []*command{specListCmd, specPutCmd, specGetCmd}}

func (a *App) renderSpecList(w io.Writer, resp *client.Response) error {
	l, err := decode[listOf[model.SpecSummary]](resp)
	if err != nil {
		return err
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "스펙 문서가 없습니다.")
		return nil
	}
	tb := &table{header: []string{"SLUG", "KIND", "REV", "ARCHIVED", "CREATED_SESSION", "UPDATED_SESSION", "TITLE"}}
	for _, s := range l.Items {
		tb.add(
			s.Slug,
			s.Kind,
			strconv.Itoa(s.CurrentRevisionNo),
			yesNo(s.Archived),
			formatSessionSummary(s.CreatedSession),
			formatSessionSummary(s.UpdatedSession),
			s.Title,
		)
	}
	tb.write(w, a.TermWidth)
	footer(w, len(l.Items), l.Total, l.Offset)
	return nil
}

func (a *App) renderSpec(w io.Writer, resp *client.Response) error {
	s, err := decode[model.SpecDocument](resp)
	if err != nil {
		return err
	}
	pairs := [][2]string{
		{"project", s.Project},
		{"slug", s.Slug},
		{"kind", s.Kind},
		{"title", s.Title},
		{"tags", joinOr(s.Tags, "-")},
		{"revision", strconv.Itoa(s.CurrentRevisionNo)},
		{"archived", yesNo(s.Archived)},
		{"sha256", s.SHA256},
		{"size_bytes", strconv.Itoa(s.SizeBytes)},
		{"created", formatTime(s.CreatedAt, a.Location) + " (" + s.CreatedBy + ")"},
		{"updated", formatTime(s.UpdatedAt, a.Location) + " (" + s.UpdatedBy + ")"},
	}
	pairs = appendSessionField(pairs, "created_session", s.CreatedSession)
	pairs = appendSessionField(pairs, "updated_session", s.UpdatedSession)
	fields(w, pairs)
	if s.Content != nil && strings.TrimSpace(*s.Content) != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, strings.TrimRight(*s.Content, "\n"))
	}
	return nil
}

var specListCmd = &command{
	name: "list", summary: "스펙 문서 목록",
	usage: `사용법: agb spec list <PROJECT> [옵션]
        agb spec list -p <PROJECT> [옵션]

옵션:
  --project, -p <KEY>     프로젝트 키 또는 personal(--user 필수). <PROJECT> 인자 대신 줍니다
  --kind <K>              종류 필터. 쉼표 OR
  --include-archived      아카이브된 스펙도 포함
  --limit <N>             최대 200. 기본 50
  --offset <N>
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("spec list", g)
		var project string
		var f client.SpecFilter
		fs.StringVar(&project, "project", "", "")
		fs.StringVar(&project, "p", "", "")
		fs.StringVar(&f.Kind, "kind", "", "")
		fs.BoolVar(&f.IncludeArchived, "include-archived", false, "")
		fs.IntVar(&f.Limit, "limit", 0, "")
		fs.IntVar(&f.Offset, "offset", 0, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		project, err = singleProjectArg(project, pos)
		if err != nil {
			return err
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if err := checkPersonalScopeUser(c, project, false); err != nil {
			return err
		}
		resp, err := c.ListSpecs(ctx, project, f)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderSpecList)
	},
}

var specPutCmd = &command{
	name: "put", summary: "스펙 문서를 만들거나 새 개정으로 갱신",
	usage: `사용법: agb spec put <PROJECT> <slug> --body-file <파일|-> [옵션]

같은 slug 가 있으면 새 개정을 쌓습니다. 본문은 UTF-8 텍스트·마크다운 2MiB 이하입니다.
<PROJECT>에는 프로젝트 키 또는 personal(--user 필수)을 쓸 수 있습니다.

옵션:
  --title <T>             제목
  --kind <K>              종류
  --tags <a,b>            태그. 쉼표로 잇습니다
  --change-summary <S>    개정 요약
  --body <TEXT>, --body-file <PATH|->   본문
  --wait                  색인이 끝날 때까지 기다립니다(최대 15초). 응답에 ingest_status 와 supersedes 후보가 담깁니다
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("spec put", g)
		var title, kind, tags, summary, body, bodyFile string
		var wait bool
		fs.StringVar(&title, "title", "", "")
		fs.StringVar(&kind, "kind", "", "")
		fs.StringVar(&tags, "tags", "", "")
		fs.StringVar(&summary, "change-summary", "", "")
		fs.StringVar(&body, "body", "", "")
		fs.StringVar(&bodyFile, "body-file", "", "")
		fs.BoolVar(&wait, "wait", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if len(pos) != 2 {
			return usageErrorf("<PROJECT>와 <slug> 인자가 필요합니다.")
		}
		text, present, err := a.readBody(fs, body, bodyFile)
		if err != nil {
			return err
		}
		if !present {
			return usageErrorf("--body 또는 --body-file 이 필요합니다.")
		}
		in := map[string]any{"content": text, "title": title, "kind": kind, "change_summary": summary, "tags": splitCSV(tags)}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if err := checkPersonalScopeUser(c, pos[0], false); err != nil {
			return err
		}
		resp, err := c.UpsertSpec(ctx, pos[0], pos[1], in, wait)
		if err != nil {
			return err
		}
		return a.emit(g, resp, renderPretty)
	},
}

var specGetCmd = &command{
	name: "get", summary: "스펙 문서 조회 (--content 는 원문만)",
	usage: `사용법: agb spec get <PROJECT> <slug> [--content]
        agb spec get -p <PROJECT> <slug> [--content]

옵션:
  --project, -p <KEY>     프로젝트 키 또는 personal(--user 필수). <PROJECT> 인자 대신 줍니다
  --content               원문만 그대로 출력합니다
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("spec get", g)
		var content bool
		var projects stringList
		fs.BoolVar(&content, "content", false, "")
		fs.Var(&projects, "project", "")
		fs.Var(&projects, "p", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		project, slug, err := docGetTarget(projects, pos)
		if err != nil {
			return err
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if err := checkPersonalScopeUser(c, project, false); err != nil {
			return err
		}
		resp, err := c.GetSpec(ctx, project, slug)
		if err != nil {
			return err
		}
		if !content {
			return a.emit(g, resp, a.renderSpec)
		}
		s, err := decode[model.SpecDocument](resp)
		if err != nil {
			return err
		}
		if s.Content == nil {
			return errors.New("응답에 원문이 없습니다.")
		}
		_, err = io.WriteString(a.Stdout, *s.Content)
		return err
	},
}

var recordCmd = &command{name: "record", summary: "불변 기록 문서 목록·조회·추가·아카이브 (--wait 로 색인 완료까지 대기)", subs: []*command{recordListCmd, recordGetCmd, recordAddCmd, recordArchiveCmd, recordUnarchiveCmd}}

func (a *App) renderRecordList(w io.Writer, resp *client.Response) error {
	l, err := decode[listOf[model.RecordSummary]](resp)
	if err != nil {
		return err
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(w, "기록 문서가 없습니다.")
		return nil
	}
	tb := &table{header: []string{"NAME", "KIND", "ARCHIVED", "CREATED_SESSION", "UPDATED_SESSION", "TITLE"}}
	for _, r := range l.Items {
		tb.add(
			r.Name,
			r.Kind,
			yesNo(r.Archived),
			formatSessionSummary(r.CreatedSession),
			formatSessionSummary(r.UpdatedSession),
			r.Title,
		)
	}
	tb.write(w, a.TermWidth)
	footer(w, len(l.Items), l.Total, l.Offset)
	return nil
}

func (a *App) renderRecord(w io.Writer, resp *client.Response) error {
	r, err := decode[model.RecordDocument](resp)
	if err != nil {
		return err
	}
	pairs := [][2]string{
		{"project", r.Project},
		{"name", r.Name},
		{"kind", r.Kind},
		{"title", r.Title},
		{"tags", joinOr(r.Tags, "-")},
		{"archived", yesNo(r.Archived)},
		{"imported", yesNo(r.Imported)},
		{"source_path", deref(r.SourcePath, "-")},
		{"sha256", r.SHA256},
		{"size_bytes", strconv.Itoa(r.SizeBytes)},
		{"created", formatTime(r.CreatedAt, a.Location) + " (" + r.CreatedBy + ")"},
		{"updated", formatTime(r.UpdatedAt, a.Location) + " (" + r.UpdatedBy + ")"},
	}
	pairs = appendSessionField(pairs, "created_session", r.CreatedSession)
	pairs = appendSessionField(pairs, "updated_session", r.UpdatedSession)
	fields(w, pairs)
	if r.Content != nil && strings.TrimSpace(*r.Content) != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, strings.TrimRight(*r.Content, "\n"))
	}
	return nil
}

var recordListCmd = &command{
	name: "list", summary: "기록 문서 목록 (--session 으로 세션별 조회)",
	usage: `사용법: agb record list <PROJECT> [옵션]
        agb record list -p <PROJECT> [옵션]

GET /v1/projects/{key}/records. 프로젝트의 불변 기록 문서를 조회합니다.

옵션:
  --project, -p <KEY>     프로젝트 키 또는 personal(--user 필수). <PROJECT> 인자 대신 줍니다
  --kind <K>              종류 필터. 쉼표 OR
  --session <세션>        세션 필터 (<세션 ID> 또는 <행위자>/<세션 ID>)
  --include-archived      아카이브된 기록도 포함
  --limit <N>             최대 200. 기본 50
  --offset <N>
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("record list", g)
		var project string
		var f client.RecordFilter
		fs.StringVar(&project, "project", "", "")
		fs.StringVar(&project, "p", "", "")
		fs.StringVar(&f.Kind, "kind", "", "")
		fs.StringVar(&f.Session, "session", "", "")
		fs.BoolVar(&f.IncludeArchived, "include-archived", false, "")
		fs.IntVar(&f.Limit, "limit", 0, "")
		fs.IntVar(&f.Offset, "offset", 0, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		project, err = singleProjectArg(project, pos)
		if err != nil {
			return err
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if err := checkPersonalScopeUser(c, project, false); err != nil {
			return err
		}
		resp, err := c.ListRecords(ctx, project, f)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderRecordList)
	},
}

var recordGetCmd = &command{
	name: "get", summary: "기록 문서 단건 (--content 는 원문만)",
	usage: `사용법: agb record get <PROJECT> <이름> [--content]
        agb record get -p <PROJECT> <이름> [--content]

옵션:
  --project, -p <KEY>     프로젝트 키 또는 personal(--user 필수). <PROJECT> 인자 대신 줍니다
  --content               원문만 그대로 출력합니다
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("record get", g)
		var content bool
		var projects stringList
		fs.BoolVar(&content, "content", false, "")
		fs.Var(&projects, "project", "")
		fs.Var(&projects, "p", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		project, name, err := docGetTarget(projects, pos)
		if err != nil {
			return err
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if err := checkPersonalScopeUser(c, project, false); err != nil {
			return err
		}
		resp, err := c.GetRecord(ctx, project, name)
		if err != nil {
			return err
		}
		if !content {
			return a.emit(g, resp, a.renderRecord)
		}
		r, err := decode[model.RecordDocument](resp)
		if err != nil {
			return err
		}
		if r.Content == nil {
			return errors.New("응답에 원문이 없습니다.")
		}
		_, err = io.WriteString(a.Stdout, *r.Content)
		return err
	},
}

var recordAddCmd = &command{
	name: "add", summary: "기록 문서 추가",
	usage: `사용법: agb record add <PROJECT> <이름> --kind <K> --body-file <파일|-> [옵션]

기록 문서는 한 번 쓰면 바꾸지 않습니다. 같은 이름이 있으면 409 입니다.
<PROJECT>에는 프로젝트 키 또는 personal(--user 필수)을 쓸 수 있습니다.

옵션:
  --kind <K>              종류(필수)
  --title <T>             제목
  --tags <a,b>            태그
  --body <TEXT>, --body-file <PATH|->   본문
  --wait                  색인이 끝날 때까지 기다립니다(최대 15초)
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("record add", g)
		var title, kind, tags, body, bodyFile string
		var wait bool
		fs.StringVar(&title, "title", "", "")
		fs.StringVar(&kind, "kind", "", "")
		fs.StringVar(&tags, "tags", "", "")
		fs.StringVar(&body, "body", "", "")
		fs.StringVar(&bodyFile, "body-file", "", "")
		fs.BoolVar(&wait, "wait", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if len(pos) != 2 {
			return usageErrorf("<PROJECT>와 <이름> 인자가 필요합니다.")
		}
		if kind == "" {
			return usageErrorf("--kind 가 필요합니다.")
		}
		text, present, err := a.readBody(fs, body, bodyFile)
		if err != nil {
			return err
		}
		if !present {
			return usageErrorf("--body 또는 --body-file 이 필요합니다.")
		}
		in := map[string]any{"name": pos[1], "kind": kind, "title": title, "tags": splitCSV(tags), "content": text}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if err := checkPersonalScopeUser(c, pos[0], false); err != nil {
			return err
		}
		resp, err := c.CreateRecord(ctx, pos[0], in, wait)
		if err != nil {
			return err
		}
		return a.emit(g, resp, renderPretty)
	},
}

func recordArchiveCommand(name, summary, usage string, call func(c *client.Client, ctx context.Context, project, recName string) (*client.Response, error)) *command {
	return &command{
		name: name, summary: summary, usage: usage,
		run: func(a *App, ctx context.Context, g *globals, args []string) error {
			fs := leafFlags("record "+name, g)
			var projects stringList
			fs.Var(&projects, "project", "")
			fs.Var(&projects, "p", "")
			pos, err := parseArgs(fs, args)
			if err != nil {
				return err
			}
			project, recName, err := docGetTarget(projects, pos)
			if err != nil {
				return err
			}
			c, err := a.client(g, true)
			if err != nil {
				return err
			}
			if err := checkPersonalScopeUser(c, project, false); err != nil {
				return err
			}
			resp, err := call(c, ctx, project, recName)
			if err != nil {
				return err
			}
			return a.emit(g, resp, a.renderRecord)
		},
	}
}

var recordArchiveCmd = recordArchiveCommand("archive", "기록 문서를 아카이브로 표시",
	`사용법: agb record archive <PROJECT> <이름>
        agb record archive -p <PROJECT> <이름>

불변 기록 문서에 아카이브 표시를 하고 RAG 검색 청크(rag_chunk)에도 즉시 반영합니다.
이미 아카이브 상태이면 아무것도 바꾸지 않고 성공합니다.

옵션:
  --project, -p <KEY>     프로젝트 키 또는 personal(--user 필수). <PROJECT> 인자 대신 줍니다
`, func(c *client.Client, ctx context.Context, project, recName string) (*client.Response, error) {
		return c.ArchiveRecord(ctx, project, recName)
	})

var recordUnarchiveCmd = recordArchiveCommand("unarchive", "기록 문서의 아카이브 표시를 해제",
	`사용법: agb record unarchive <PROJECT> <이름>
        agb record unarchive -p <PROJECT> <이름>

불변 기록 문서의 아카이브 표시를 해제하고 RAG 검색 청크(rag_chunk)에도 즉시 반영합니다.
아카이브 상태가 아니면 아무것도 바꾸지 않고 성공합니다.

옵션:
  --project, -p <KEY>     프로젝트 키 또는 personal(--user 필수). <PROJECT> 인자 대신 줍니다
`, func(c *client.Client, ctx context.Context, project, recName string) (*client.Response, error) {
		return c.UnarchiveRecord(ctx, project, recName)
	})

// --- epic ---

var epicCmd = &command{name: "epic", summary: "에픽 관리 (에픽 → 마일스톤 → 이슈 3단계의 최상위)", subs: []*command{
	epicListCmd, epicGetCmd, epicCreateCmd, epicUpdateCmd, epicCloseCmd, epicReopenCmd,
}}

type epicRow struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

type epicList struct {
	Items  []epicRow `json:"items"`
	Total  int       `json:"total"`
	Offset int       `json:"offset"`
}

var epicListCmd = &command{
	name: "list", summary: "에픽 목록",
	usage: "사용법: agb epic list --project <KEY> [--status <S>]\n\n--status 는 open(기본), closed, deleted 를 쉼표로 잇거나 all 입니다.\n",
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("epic list", g)
		var project, status string
		fs.StringVar(&project, "project", "", "")
		fs.StringVar(&project, "p", "", "")
		fs.StringVar(&status, "status", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		if project == "" {
			return usageErrorf("--project 가 필요합니다.")
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.ListEpics(ctx, project, status)
		if err != nil {
			return err
		}
		return a.emit(g, resp, func(w io.Writer, resp *client.Response) error {
			l, err := decode[epicList](resp)
			if err != nil {
				return err
			}
			if len(l.Items) == 0 {
				fmt.Fprintln(w, "에픽이 없습니다.")
				return nil
			}
			tb := &table{header: []string{"KEY", "STATUS", "TITLE"}}
			for _, e := range l.Items {
				tb.add(e.Key, e.Status, e.Title)
			}
			tb.write(w, a.TermWidth)
			footer(w, len(l.Items), l.Total, l.Offset)
			return nil
		})
	},
}

func (a *App) renderEpic(w io.Writer, resp *client.Response) error {
	e, err := decode[model.Epic](resp)
	if err != nil {
		return err
	}
	pairs := [][2]string{
		{"key", e.Key},
		{"project", e.Project},
		{"title", e.Title},
		{"status", string(e.Status)},
		{"source_issue", deref(e.SourceIssueKey, "-")},
		{"closed", formatTimePtr(e.ClosedAt, a.Location)},
		{"created", formatTime(e.CreatedAt, a.Location) + " (" + e.CreatedBy + ")"},
		{"updated", formatTime(e.UpdatedAt, a.Location) + " (" + e.UpdatedBy + ")"},
	}
	pairs = appendSessionField(pairs, "created_session", e.CreatedSession)
	pairs = appendSessionField(pairs, "updated_session", e.UpdatedSession)
	fields(w, pairs)
	if strings.TrimSpace(e.Description) != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, strings.TrimRight(e.Description, "\n"))
	}
	return nil
}

var epicGetCmd = &command{
	name: "get", summary: "에픽 조회",
	usage: "사용법: agb epic get <KEY>\n",
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		pos, err := parseArgs(leafFlags("epic get", g), args)
		if err != nil {
			return err
		}
		key, err := one(pos, "<KEY>")
		if err != nil {
			return err
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.GetEpic(ctx, key)
		if err != nil {
			return err
		}
		if err := a.emit(g, resp, a.renderEpic); err != nil || g.fields != "" || a.jsonOutput(g) {
			return err
		}
		a.printEpicSpanSummary(ctx, c, key)
		return nil
	},
}

var epicCreateCmd = &command{
	name: "create", summary: "에픽 만들기",
	usage: `사용법: agb epic create --project <KEY> --key <EPIC-KEY> <제목> [옵션]

옵션:
  --description <TEXT>    설명
  --source-issue <KEY>    이 에픽의 출처 이슈 키
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("epic create", g)
		var project, key, desc, source string
		fs.StringVar(&project, "project", "", "")
		fs.StringVar(&project, "p", "", "")
		fs.StringVar(&key, "key", "", "")
		fs.StringVar(&desc, "description", "", "")
		fs.StringVar(&source, "source-issue", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if project == "" || key == "" || len(pos) == 0 {
			return usageErrorf("--project, --key 와 <제목>이 필요합니다.")
		}
		in := map[string]any{"key": key, "title": strings.Join(pos, " "), "description": desc}
		if source != "" {
			in["source_issue_key"] = source
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.CreateEpic(ctx, project, in)
		if err != nil {
			return err
		}
		return a.emit(g, resp, renderPretty)
	},
}

var epicUpdateCmd = &command{
	name: "update", summary: "에픽 수정",
	usage: "사용법: agb epic update <KEY> [--title <T>] [--description <TEXT>] [--status <open|closed>]\n",
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("epic update", g)
		var title, desc, status string
		fs.StringVar(&title, "title", "", "")
		fs.StringVar(&desc, "description", "", "")
		fs.StringVar(&status, "status", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		key, err := one(pos, "<KEY>")
		if err != nil {
			return err
		}
		patch := map[string]any{}
		for field, v := range map[string]string{"title": title, "description": desc, "status": status} {
			if isSet(fs, field) {
				patch[field] = v
			}
		}
		if len(patch) == 0 {
			return usageErrorf("바꿀 필드가 없습니다. --title, --description, --status 중 하나를 주세요.")
		}
		return epicPatch(a, ctx, g, key, patch)
	},
}

func epicPatch(a *App, ctx context.Context, g *globals, key string, patch map[string]any) error {
	c, err := a.client(g, true)
	if err != nil {
		return err
	}
	resp, err := c.PatchEpic(ctx, key, patch)
	if err != nil {
		return err
	}
	return a.emit(g, resp, renderPretty)
}

func epicStatusCmd(name, summary, status string) *command {
	return &command{
		name: name, summary: summary,
		usage: "사용법: agb epic " + name + " <KEY>\n\n에픽 상태를 " + status + " 로 바꿉니다.\n",
		run: func(a *App, ctx context.Context, g *globals, args []string) error {
			pos, err := parseArgs(leafFlags("epic "+name, g), args)
			if err != nil {
				return err
			}
			key, err := one(pos, "<KEY>")
			if err != nil {
				return err
			}
			return epicPatch(a, ctx, g, key, map[string]any{"status": status})
		},
	}
}

var (
	epicCloseCmd  = epicStatusCmd("close", "에픽 닫기", "closed")
	epicReopenCmd = epicStatusCmd("reopen", "에픽 다시 열기", "open")
)

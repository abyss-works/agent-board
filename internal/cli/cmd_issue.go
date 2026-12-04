package cli

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

var issueCmd = &command{name: "issue", summary: "이슈 관리", subs: []*command{
	issueListCmd, issueGetCmd, issueCreateCmd, issueUpdateCmd, issueDeleteCmd, issueVerifyCmd, issueUnverifyCmd,
	issueClaimCmd, issueUnclaimCmd, issueClaimsCmd, issueCommentCmd, issueActivityCmd,
}, hints: map[string][]string{"comments": {"comment", "activity"}}}

// issueFilterFlags registers the shared list filters.
func issueFilterFlags(fs *flag.FlagSet, f *client.IssueFilter, labels, topics, milestones *stringList) {
	fs.StringVar(&f.Project, "project", "", "")
	fs.StringVar(&f.Project, "p", "", "")
	fs.StringVar(&f.Status, "status", "", "")
	fs.StringVar(&f.Type, "type", "", "")
	fs.StringVar(&f.Priority, "priority", "", "")
	fs.Var(labels, "label", "")
	fs.Var((*stringList)(&f.Refs), "ref", "")
	fs.Var(topics, "topic", "")
	fs.Var(milestones, "milestone", "")
	fs.StringVar(&f.Parent, "parent", "", "")
	fs.StringVar(&f.Verification, "verification", "", "")
	fs.BoolVar(&f.Dormant, "dormant", false, "")
	fs.StringVar(&f.CreatedBy, "created-by", "", "")
	fs.StringVar(&f.UpdatedBy, "updated-by", "", "")
	fs.StringVar(&f.StatusChangedBy, "status-changed-by", "", "")
	fs.StringVar(&f.Sort, "sort", "", "")
	fs.IntVar(&f.Limit, "limit", 0, "")
	fs.IntVar(&f.Offset, "offset", 0, "")
}

const issueFilterUsage = `  --project, -p <P>       프로젝트 키. 쉼표로 여러 개(OR)
  --status <S>            backlog, doing, review, done, cancelled, deleted 를 쉼표로 잇거나
                          open(열린 셋), closed, all. 기본 open
  --type <T>              feature, bug, design, idea, observation. 쉼표 OR
  --priority <P>          P0, P1, P2, P3. 쉼표 OR
  --label <L>             라벨. 반복하면 AND
  --ref <종류:값>         이 참조가 붙은 이슈. 값까지 정확히 같아야 함. 반복하면 AND
  --topic <T>            주제의 ID나 경로("대주제", "대주제/주제"), none 이면 주제가 없는 이슈.
                          대주제를 주면 그 아래 주제의 이슈도 포함. 반복하면 OR. 경로는 --project 하나가 필요
  --milestone <M>         마일스톤의 ID나 이름, none 이면 마일스톤이 없는 이슈. 반복하면 OR.
                          이름은 --project 하나가 필요하고, 삭제된 마일스톤을 포함해 정확히 같은 이름을 찾음
  --parent <KEY|none>     상위 이슈. none 이면 상위가 없는 이슈
  --verification <V>      none, pending, verified. 쉼표 OR
  --dormant               30일 넘게 활동(수정, 댓글)이 없는 열린 이슈만. 표시만 하고 닫지 않음
  --created-by, --updated-by, --status-changed-by <행위자>   쉼표 OR
  --sort <F>              priority, created_at, updated_at, key, relevance. 쉼표로 여러 개, - 는 내림차순
  --limit <N>             최대 200. 기본 50
  --offset <N>
`

var issueListCmd = &command{
	name: "list", summary: "이슈 목록 (필터, 정렬, 검색)",
	usage: `사용법: agb issue list [옵션]

옵션:
` + issueFilterUsage + `  -q <검색어>             이슈 키, 제목, 본문의 키워드 검색(모든 단어 포함 AND, 접두 일치, 큰따옴표는 구).
                          의미 검색은 하지 않음. 결과에 snippet 이 붙고 정렬 기본은 관련도 순. 자세한 규칙은 agb search --help
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue list", g)
		var f client.IssueFilter
		var labels, topics, milestones stringList
		issueFilterFlags(fs, &f, &labels, &topics, &milestones)
		fs.StringVar(&f.Query, "q", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		f.Labels = labels
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if len(topics) > 0 {
			if f.Topic, err = a.topicFilterValue(ctx, c, f.Project, topics); err != nil {
				return err
			}
		}
		if len(milestones) > 0 {
			if f.Milestone, err = a.milestoneFilterValue(ctx, c, f.Project, milestones); err != nil {
				return err
			}
		}
		resp, err := c.ListIssues(ctx, f)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderIssueList)
	},
}

var searchCmd = &command{
	name: "search", summary: "이슈 키워드 검색 (모든 단어 포함, 관련도 순)",
	usage: `사용법: agb search <검색어...> [옵션]

이슈의 키, 제목, 본문을 키워드로 검색합니다. 여러 단어는 모두 포함(AND)이고, 각 단어는 앞부분이 같으면
일치합니다(접두 일치). 단어 수에 상한이 있습니다. 전체를 큰따옴표로 감싸면 구(phrase) 하나로 찾고, 이때는
접두 일치와 단어 수 상한이 적용되지 않습니다.
의미 검색은 하지 않으므로 단어가 일치하지 않는 이슈는 나오지 않고, 댓글과 기록 문서도 찾지 않습니다.
뜻으로 찾거나 댓글·문서까지 찾으려면 agb find 나 agb recall 을 씁니다.
agb issue list -q 와 같고, 정렬 기본은 관련도 순입니다(--sort 로 바꿉니다). 상태 기본값은 open 이므로
닫힌 이슈까지 찾으려면 --status all 을 줍니다.

옵션:
` + issueFilterUsage,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("search", g)
		var f client.IssueFilter
		var labels, topics, milestones stringList
		issueFilterFlags(fs, &f, &labels, &topics, &milestones)
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return usageErrorf("검색어가 필요합니다.")
		}
		f.Query = strings.Join(pos, " ")
		f.Labels = labels
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if len(topics) > 0 {
			if f.Topic, err = a.topicFilterValue(ctx, c, f.Project, topics); err != nil {
				return err
			}
		}
		if len(milestones) > 0 {
			if f.Milestone, err = a.milestoneFilterValue(ctx, c, f.Project, milestones); err != nil {
				return err
			}
		}
		resp, err := c.ListIssues(ctx, f)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderIssueList)
	},
}

var issueGetCmd = &command{
	name: "get", summary: "이슈 단건 (본문 포함). 키를 여러 개 받음", aliases: []string{"show"},
	usage: `사용법: agb issue get <KEY>...

키를 여러 개 주면 차례로 조회합니다. JSON 출력은 이슈의 배열입니다.
본문만 원문으로 읽으려면 --fields body --text 입니다.
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		keys, err := parseArgs(leafFlags("issue get", g), args)
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			return usageErrorf("<KEY> 인자가 필요합니다.")
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if len(keys) == 1 {
			resp, err := c.GetIssue(ctx, keys[0])
			if err != nil {
				return err
			}
			if err := a.emit(g, resp, a.renderIssue); err != nil || g.fields != "" || a.jsonOutput(g) {
				return err
			}
			return a.printLatestLocation(ctx, c, resp, keys[0])
		}
		resps := make([]*client.Response, len(keys))
		for n, key := range keys {
			if resps[n], err = c.GetIssue(ctx, key); err != nil {
				return err
			}
		}
		return a.emitMany(g, resps, a.renderIssue)
	},
}

const bodyUsage = `  --body <텍스트>         본문(마크다운). 짧은 본문용
  --body-file <경로|->    본문을 파일에서 읽습니다. - 는 표준 입력. 긴 본문과 에이전트용
`

// templateUsage tells where the template check of the server shows up.
const templateUsage = `
에이전트가 만드는 이슈는 서버가 본문에 종류별 템플릿의 "## 제목"이 순서대로 모두 있는지 검사합니다
(생성, 그리고 본문이나 종류를 바꾸는 수정). 템플릿은 agb template show <type> 으로 받습니다.
`

// checkDecision rejects an empty --decision-needed. A question is cleared, or
// left out on create, with none.
func checkDecision(fs *flag.FlagSet, v string) error {
	if isSet(fs, "decision-needed") && v == "" {
		return usageErrorf("--decision-needed 값이 비어 있습니다. 질문을 주거나, 없애려면 none 을 주세요.")
	}
	return nil
}

// checkVerifyNote rejects an empty --verify-note. A note is cleared, or left
// out on create, with none.
func checkVerifyNote(fs *flag.FlagSet, v string) error {
	if isSet(fs, "verify-note") && v == "" {
		return usageErrorf("--verify-note 값이 비어 있습니다. 확인할 내용을 주거나, 없애려면 none 을 주세요.")
	}
	return nil
}

var issueCreateCmd = &command{
	name: "create", summary: "이슈 생성",
	usage: `사용법: agb issue create --project <P> --title <제목> [옵션]

옵션:
  --project, -p <P>       프로젝트 키 (필수)
  --title, -t <제목>      1~200자 (필수). 50자 이내로 종류별 형식에 맞춰 씁니다. feature "<사용자>는 <무엇>을 할 수 있다",
                          bug "<위치>에서 <현상> 문제 수정", design "<주제> 결정", idea "<무엇> 검토",
                          observation "<대상>의 <현상> 관찰". 자세한 규칙은 agb skill show 가 출력하는 스킬의 "2. 등록할 때"를 봅니다.
  --type <T>              feature(기본), bug, design, idea, observation
  --priority <P>          P0, P1, P2, P3. 생략하면 bug는 P1, idea·observation은 P3, 그 밖의 종류는 P2. P0는 운영 장애, 데이터 손실, 보안 결함에만 쓰며 서버가 자동으로 매기지 않는다
  --status <S>            기본 backlog
` + bodyUsage + `  --label <L>             라벨. 반복 가능
  --parent <KEY>          상위 이슈
  --depends-on <KEY>      선행 이슈. 반복 가능
  --ref <종류:값>         참조. 종류는 repo, file, url, pr, issue, doc, commit, jira, mr, adr. 반복 가능
  --recheck <조건>        observation 의 재검토 조건 (observation 이면 필수)
  --decision-needed <질문|none>  사용자의 결정이 필요한 질문. 1~500자. 생략하거나 none 이면 없음
  --topic <T>             주제의 ID나 경로("대주제", "대주제/주제"). agb topic list -p <KEY> 로 확인합니다
  --milestone <M>         마일스톤의 ID나 이름. 이름은 프로젝트의 마일스톤(agb milestone list -p <KEY> --status all)에서
                          정확히 같은 것을 찾고, 없거나 둘 이상이면 오류입니다. 숫자만 있는 값은 ID로 봅니다
  --verification <V>      사용자 검증 필요 여부. none(기본) 또는 pending. 화면·사용감 등 직접 확인이 필요한 항목만 pending
  --verify-note <문구|none>  사용자가 무엇을 확인할지 적는 메모. 1~500자. --verification 을 생략하고 주면 pending 으로 설정
` + templateUsage,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue create", g)
		var project, title, typ, priority, status, body, bodyFile, parent, recheck, decision, topic, milestone, verification, verifyNote string
		var labels, deps, refs stringList
		fs.StringVar(&project, "project", "", "")
		fs.StringVar(&project, "p", "", "")
		fs.StringVar(&title, "title", "", "")
		fs.StringVar(&title, "t", "", "")
		fs.StringVar(&typ, "type", "", "")
		fs.StringVar(&priority, "priority", "", "")
		fs.StringVar(&status, "status", "", "")
		fs.StringVar(&body, "body", "", "")
		fs.StringVar(&bodyFile, "body-file", "", "")
		fs.Var(&labels, "label", "")
		fs.StringVar(&parent, "parent", "", "")
		fs.Var(&deps, "depends-on", "")
		fs.Var(&refs, "ref", "")
		fs.StringVar(&recheck, "recheck", "", "")
		fs.StringVar(&decision, "decision-needed", "", "")
		fs.StringVar(&topic, "topic", "", "")
		fs.StringVar(&milestone, "milestone", "", "")
		fs.StringVar(&verification, "verification", "", "")
		fs.StringVar(&verifyNote, "verify-note", "", "")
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
		if title == "" {
			return usageErrorf("--title 이 필요합니다.")
		}
		if err := checkDecision(fs, decision); err != nil {
			return err
		}
		if err := checkVerifyNote(fs, verifyNote); err != nil {
			return err
		}
		in := map[string]any{"project": project, "title": title}
		for name, v := range map[string]string{"type": typ, "priority": priority, "status": status, "parent": parent, "recheck_condition": recheck} {
			if v != "" {
				in[name] = v
			}
		}
		if decision != "" && decision != "none" {
			in["decision_needed"] = decision
		}
		if verifyNote != "" && verifyNote != "none" {
			in["verification_note"] = verifyNote
			if !isSet(fs, "verification") {
				in["verification_state"] = string(model.VerificationPending)
			}
		}
		if isSet(fs, "verification") {
			in["verification_state"] = verification
		}
		text, present, err := a.readBody(fs, body, bodyFile)
		if err != nil {
			return err
		}
		if present {
			in["body"] = text
		}
		for name, list := range map[string]stringList{"labels": labels, "depends_on": deps, "refs": refs} {
			if len(list) > 0 {
				in[name] = []string(list)
			}
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if isSet(fs, "topic") && topic != "none" {
			id, err := a.topicID(ctx, c, project, topic, false)
			if err != nil {
				return err
			}
			in["topic"] = id
		}
		if isSet(fs, "milestone") && milestone != "none" {
			id, err := a.milestoneID(ctx, c, project, milestone)
			if err != nil {
				return err
			}
			in["milestone"] = id
		}
		resp, err := c.CreateIssue(ctx, in)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderIssue)
	},
}

// arrayEdit is the replace / add / remove triple of one array field.
type arrayEdit struct {
	field   string
	flag    string
	replace stringList
	add     stringList
	remove  stringList
}

func (e *arrayEdit) register(fs *flag.FlagSet) {
	fs.Var(&e.replace, e.flag, "")
	fs.Var(&e.add, "add-"+e.flag, "")
	fs.Var(&e.remove, "remove-"+e.flag, "")
}

func (e *arrayEdit) edits() bool { return len(e.add) > 0 || len(e.remove) > 0 }

// apply merges the edit into the current array, keeping order and
// dropping duplicates.
func (e *arrayEdit) apply(current []string) []string {
	drop := map[string]bool{}
	for _, v := range e.remove {
		drop[v] = true
	}
	out := []string{}
	seen := map[string]bool{}
	for _, v := range append(append([]string{}, current...), e.add...) {
		if drop[v] || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

var issueUpdateCmd = &command{
	name: "update", summary: "이슈 수정 (JSON Merge Patch, 상태 변경 포함)",
	usage: `사용법: agb issue update <KEY> [옵션]

준 옵션만 바꿉니다. 배열(--label, --depends-on, --ref)은 통째로 바뀌고, --add-*/--remove-* 는
현재 값을 읽은 뒤 ETag 를 If-Match 로 보내 동시 수정을 막습니다. 그 사이 바뀌었으면 412 로 실패합니다.

옵션:
  --title <제목>
  --type <T>              observation 으로 바꾸면 --recheck 를 함께 줍니다
  --priority <P>
  --status <S>            backlog, doing, review, done, cancelled, deleted
  --reason <사유>         상태 변경의 사유. 1~500자. cancelled, deleted 로 바꿀 때는 필수이고,
                          다른 상태로 바꿀 때 생략하면 서버가 "이전 상태 → 새 상태"를 적습니다.
                          상태를 바꾸지 않는 요청에는 쓸 수 없습니다
` + bodyUsage + `  --label <L>             라벨 전체를 이 값들로 바꿈. 반복 가능
  --add-label <L>, --remove-label <L>
  --parent <KEY>          상위 이슈 설정
  --no-parent             상위 이슈 제거
  --depends-on <KEY>      선행 이슈 전체 교체. 반복 가능
  --add-depends-on <KEY>, --remove-depends-on <KEY>
  --ref <종류:값>         참조 전체 교체. 반복 가능
  --add-ref <R>, --remove-ref <R>
  --recheck <조건>        재검토 조건 설정
  --no-recheck            재검토 조건 제거 (type 을 observation 에서 바꿀 때)
  --decision-needed <질문|none>  사용자의 결정이 필요한 질문. 1~500자. none 이면 질문을 지움
  --topic <T>             주제의 ID나 경로("대주제", "대주제/주제"). none 이면 주제를 지움
  --milestone <M>         마일스톤의 ID나 이름. none 이면 마일스톤을 지움. 이름은 이슈 프로젝트의 마일스톤
                          (agb milestone list -p <KEY> --status all)에서 정확히 같은 것을 찾고, 없거나 둘 이상이면
                          오류입니다. 숫자만 있는 값은 ID로 봅니다
  --verification <V>      사용자 검증 필요 여부. none 또는 pending (검증 완료는 agb issue verify)
  --verify-note <문구|none>  사용자 검증 메모. 1~500자. none 이면 메모를 지움
  --if-match <버전>       이 버전일 때만 수정. 숫자만 주어도 됩니다
  --no-git                상태 전이 시 작업 구간 Git 스냅샷 자동 기록 생략
` + templateUsage,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue update", g)
		var title, typ, priority, status, reason, body, bodyFile, parent, recheck, decision, topic, milestone, verification, verifyNote, ifMatch string
		var noParent, noRecheck, noGit bool
		fs.StringVar(&title, "title", "", "")
		fs.StringVar(&typ, "type", "", "")
		fs.StringVar(&priority, "priority", "", "")
		fs.StringVar(&status, "status", "", "")
		fs.StringVar(&reason, "reason", "", "")
		fs.StringVar(&body, "body", "", "")
		fs.StringVar(&bodyFile, "body-file", "", "")
		fs.StringVar(&parent, "parent", "", "")
		fs.BoolVar(&noParent, "no-parent", false, "")
		fs.StringVar(&recheck, "recheck", "", "")
		fs.BoolVar(&noRecheck, "no-recheck", false, "")
		fs.StringVar(&decision, "decision-needed", "", "")
		fs.StringVar(&topic, "topic", "", "")
		fs.StringVar(&milestone, "milestone", "", "")
		fs.StringVar(&verification, "verification", "", "")
		fs.StringVar(&verifyNote, "verify-note", "", "")
		fs.StringVar(&ifMatch, "if-match", "", "")
		fs.BoolVar(&noGit, "no-git", false, "")
		arrays := []*arrayEdit{{field: "labels", flag: "label"}, {field: "depends_on", flag: "depends-on"}, {field: "refs", flag: "ref"}}
		for _, e := range arrays {
			e.register(fs)
		}
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		key, err := one(pos, "<KEY>")
		if err != nil {
			return err
		}

		patch := map[string]any{}
		for name, v := range map[string]*string{"title": &title, "type": &typ, "priority": &priority, "status": &status} {
			if isSet(fs, name) {
				patch[name] = *v
			}
		}
		if isSet(fs, "reason") {
			patch["status_reason"] = reason
		}
		text, present, err := a.readBody(fs, body, bodyFile)
		if err != nil {
			return err
		}
		if present {
			patch["body"] = text
		}
		switch {
		case isSet(fs, "parent") && noParent:
			return usageErrorf("--parent 와 --no-parent 는 함께 쓸 수 없습니다.")
		case isSet(fs, "parent"):
			patch["parent"] = parent
		case noParent:
			patch["parent"] = nil
		}
		switch {
		case isSet(fs, "recheck") && noRecheck:
			return usageErrorf("--recheck 와 --no-recheck 는 함께 쓸 수 없습니다.")
		case isSet(fs, "recheck"):
			patch["recheck_condition"] = recheck
		case noRecheck:
			patch["recheck_condition"] = nil
		}
		if err := checkDecision(fs, decision); err != nil {
			return err
		}
		switch {
		case decision == "none":
			patch["decision_needed"] = nil
		case decision != "":
			patch["decision_needed"] = decision
		}
		if err := checkVerifyNote(fs, verifyNote); err != nil {
			return err
		}
		if isSet(fs, "verification") {
			patch["verification_state"] = verification
		}
		switch {
		case verifyNote == "none":
			patch["verification_note"] = nil
		case verifyNote != "":
			patch["verification_note"] = verifyNote
		}
		needRead := false
		for _, e := range arrays {
			if len(e.replace) > 0 && e.edits() {
				return usageErrorf("--%s 와 --add-%s/--remove-%s 는 함께 쓸 수 없습니다.", e.flag, e.flag, e.flag)
			}
			if len(e.replace) > 0 {
				patch[e.field] = []string(e.replace)
			}
			if e.edits() {
				needRead = true
			}
		}
		if len(patch) == 0 && !needRead && !isSet(fs, "topic") && !isSet(fs, "milestone") {
			return usageErrorf("바꿀 필드가 없습니다.")
		}

		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		if isSet(fs, "topic") {
			if topic == "none" {
				patch["topic"] = nil
			} else {
				keyProject, _, _ := model.ParseIssueKey(key)
				id, err := a.topicID(ctx, c, keyProject, topic, false)
				if err != nil {
					return err
				}
				patch["topic"] = id
			}
		}
		if isSet(fs, "milestone") {
			if milestone == "none" {
				patch["milestone"] = nil
			} else {
				keyProject, _, _ := model.ParseIssueKey(key)
				id, err := a.milestoneID(ctx, c, keyProject, milestone)
				if err != nil {
					return err
				}
				patch["milestone"] = id
			}
		}
		version := quoteETag(ifMatch)
		if needRead {
			resp, err := c.GetIssue(ctx, key)
			if err != nil {
				return err
			}
			cur, err := decode[model.Issue](resp)
			if err != nil {
				return err
			}
			current := map[string][]string{"labels": cur.Labels, "depends_on": cur.DependsOn, "refs": cur.Refs}
			for _, e := range arrays {
				if e.edits() {
					patch[e.field] = e.apply(current[e.field])
				}
			}
			// The version comes from the body: a compressing proxy may turn
			// the ETag header into a weak one, which the server rejects.
			if version == "" {
				version = quoteETag(strconv.FormatInt(cur.Version, 10))
			}
		}
		resp, err := c.PatchIssue(ctx, key, patch, version)
		if err != nil {
			return err
		}
		if !noGit && isSet(fs, "status") {
			switch model.IssueStatus(status) {
			case model.StatusDoing:
				a.autoSnapshotIssueStart(ctx, c, key, nil)
			case model.StatusDone, model.StatusReview, model.StatusBacklog, model.StatusCancelled:
				a.autoSnapshotIssueEnd(ctx, c, key, nil)
			}
		}
		return a.emit(g, resp, a.renderIssue)
	},
}

var issueDeleteCmd = &command{
	name: "delete", summary: "이슈 소프트 삭제",
	usage: `사용법: agb issue delete <KEY> --reason <사유> [--if-match <버전>]

상태를 deleted 로 바꿉니다. 되살리려면 agb issue update <KEY> --status <상태>.

옵션:
  --reason <사유>         삭제 사유. 1~500자 (필수)
  --if-match <버전>       이 버전일 때만 삭제. 숫자만 주어도 됩니다
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue delete", g)
		var reason, ifMatch string
		fs.StringVar(&reason, "reason", "", "")
		fs.StringVar(&ifMatch, "if-match", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		key, err := one(pos, "<KEY>")
		if err != nil {
			return err
		}
		if !isSet(fs, "reason") {
			return usageErrorf("--reason 이 필요합니다.")
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.DeleteIssue(ctx, key, reason, quoteETag(ifMatch))
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderIssue)
	},
}

var issueVerifyCmd = &command{
	name: "verify", summary: "사용자 검증 완료 표시 (여러 개 가능)",
	usage: `사용법: agb issue verify <KEY>... [--if-match <버전>]

검증이 필요한(pending) 이슈를 검증 완료(verified)로 표시합니다. 이미 검증된 이슈는 그대로 둡니다.
여러 키를 주면 차례로 처리하고, 처음 실패하는 키에서 멈춥니다. JSON 출력은 키마다 서버 응답을 한 줄씩 냅니다.

옵션:
  --if-match <버전>       이 버전일 때만 반영. 숫자만 주어도 됩니다
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue verify", g)
		var ifMatch string
		fs.StringVar(&ifMatch, "if-match", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return usageErrorf("<KEY> 인자가 필요합니다.")
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		version := quoteETag(ifMatch)
		for _, key := range pos {
			resp, err := c.Verify(ctx, key, version)
			if err != nil {
				return err
			}
			if err := a.emit(g, resp, a.renderIssue); err != nil {
				return err
			}
		}
		return nil
	},
}

var issueUnverifyCmd = &command{
	name: "unverify", summary: "사용자 검증 완료 해제 (여러 개 가능)",
	usage: `사용법: agb issue unverify <KEY>... [--if-match <버전>]

검증 완료(verified) 이슈를 검증 필요(pending)로 되돌립니다. 검증 메모는 유지되고 이미 pending 이면 그대로 둡니다.
여러 키를 주면 차례로 처리하고, 처음 실패하는 키에서 멈춥니다.

옵션:
  --if-match <버전>       이 버전일 때만 반영. 숫자만 주어도 됩니다
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue unverify", g)
		var ifMatch string
		fs.StringVar(&ifMatch, "if-match", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return usageErrorf("<KEY> 인자가 필요합니다.")
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		version := quoteETag(ifMatch)
		for _, key := range pos {
			resp, err := c.Unverify(ctx, key, version)
			if err != nil {
				return err
			}
			if err := a.emit(g, resp, a.renderIssue); err != nil {
				return err
			}
		}
		return nil
	},
}

var issueClaimCmd = &command{
	name: "claim", summary: "이슈 점유",
	usage: `사용법: agb issue claim <KEY> [--no-git]

현재 세션으로 이슈를 점유합니다. 이미 같은 세션이 유효하게 점유 중이면 기존 점유를 돌려줍니다.
다른 세션이 유효하게 점유 중이면 409(claimed)로 실패합니다.

옵션:
  --no-git                점유 시 작업 구간 Git base_sha 자동 기록 생략
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue claim", g)
		var noGit bool
		fs.BoolVar(&noGit, "no-git", false, "")
		pos, err := parseArgs(fs, args)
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
		resp, err := c.ClaimIssue(ctx, key)
		if err != nil {
			return err
		}
		if !noGit {
			a.autoSnapshotIssueStart(ctx, c, key, nil)
		}
		return a.emit(g, resp, a.renderIssueClaim)
	},
}

var issueUnclaimCmd = &command{
	name: "unclaim", summary: "이슈 점유 해제",
	usage: `사용법: agb issue unclaim <KEY> [--outcome done|abandoned] [--reason <사유>] [--no-git]

이슈의 미해제 점유를 해제합니다. 점유한 세션 본인이나 사용자 행위자만 해제할 수 있습니다.

옵션:
  --outcome <결과>        done 또는 abandoned (생략하면 abandoned)
  --reason <사유>         해제 사유 (1~200자, 제어 문자 불가)
  --no-git                점유 해제 시 작업 구간 Git 커밋 자동 기록 생략
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue unclaim", g)
		var outcome, reason string
		var noGit bool
		fs.StringVar(&outcome, "outcome", "", "")
		fs.StringVar(&reason, "reason", "", "")
		fs.BoolVar(&noGit, "no-git", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		key, err := one(pos, "<KEY>")
		if err != nil {
			return err
		}
		body := map[string]any{}
		if isSet(fs, "outcome") {
			body["outcome"] = outcome
		}
		if isSet(fs, "reason") {
			body["reason"] = reason
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.UnclaimIssue(ctx, key, body)
		if err != nil {
			return err
		}
		if !noGit {
			a.autoSnapshotIssueEnd(ctx, c, key, nil)
		}
		return a.emit(g, resp, a.renderIssueClaim)
	},
}

var issueClaimsCmd = &command{
	name: "claims", summary: "이슈 점유 이력 (최신 먼저)",
	usage: `사용법: agb issue claims <KEY> [--limit <N>] [--offset <N>]

옵션:
  --limit <N>             최대 200. 기본 50
  --offset <N>
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue claims", g)
		var p client.Page
		fs.IntVar(&p.Limit, "limit", 0, "")
		fs.IntVar(&p.Offset, "offset", 0, "")
		pos, err := parseArgs(fs, args)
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
		resp, err := c.ListIssueClaims(ctx, key, p)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderIssueClaimList)
	},
}

var issueCommentCmd = &command{
	name: "comment", summary: "댓글 추가 (상태 변경과 함께 가능)",
	usage: `사용법: agb issue comment <KEY> [--summary <요약>] [--kind <K>] [--status <S> [--reason <사유>]] [--location [--repo <폴더>]...] (--body <텍스트> | --body-file <경로|->)

옵션:
  --summary <요약>        한 줄 요약. 1~30자, 줄바꿈 없음. 목록에 보이는 색인
  --kind <K>              지식이 담긴 댓글의 종류: decision(결정), finding(발견), lesson(교훈).
                          진행 기록에는 붙이지 않음
  --status <S>            댓글을 달기 전에 상태를 바꿈. agb issue update --status 와 같음
  --reason <사유>         상태 변경의 사유. --status 와 함께만 씀
  --location              본문 끝에 이 호스트의 작업 위치를 붙임: 호스트, 저장소별 브랜치·HEAD·원격과의 차이·
                          커밋하지 않은 파일 이름·워크트리. 파일 내용은 올리지 않음
  --repo <폴더>           작업 위치를 모을 저장소. 반복 가능. 주면 --location 을 뜻함.
                          기본은 저장소 설정 .agb.json 의 location.repos(agb help repo-config), 없으면
                          현재 폴더의 저장소 하나
  --no-git                --status 전이 시 작업 구간 Git 스냅샷 자동 기록 생략
` + bodyUsage + `
--status done 은 두 가지를 더 합니다.
  - 이슈의 작업 위치 댓글에 남은 저장소와 브랜치로, 현재 브랜치의 first-parent 이력에서 그 작업을 들인
    병합 커밋을 찾습니다. 찾으면 참조(commit:)로 붙이고 병합과 커밋 목록을 본문 끝에 붙입니다.
    찾는 저장소는 --repo 로 준 것, 없으면 --location 의 기본 저장소와 같습니다.
  - agb agenda 처럼 .agb.json 에 auto_sync 를 켠 저장소의 커밋한 기록 문서 중 서버에 없는 것을 올립니다.
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue comment", g)
		var summary, kind, body, bodyFile, status, reason string
		fs.StringVar(&summary, "summary", "", "")
		fs.StringVar(&kind, "kind", "", "")
		fs.StringVar(&body, "body", "", "")
		fs.StringVar(&bodyFile, "body-file", "", "")
		fs.StringVar(&status, "status", "", "")
		fs.StringVar(&reason, "reason", "", "")
		var location, noGit bool
		var repos stringList
		fs.BoolVar(&location, "location", false, "")
		fs.BoolVar(&noGit, "no-git", false, "")
		fs.Var(&repos, "repo", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		key, err := one(pos, "<KEY>")
		if err != nil {
			return err
		}
		if isSet(fs, "reason") && !isSet(fs, "status") {
			return usageErrorf("--reason 은 --status 와 함께만 씁니다.")
		}
		if _, ok := model.ParseCommentKind(kind); kind != "" && !ok {
			return usageErrorf("--kind 는 decision, finding, lesson 중 하나입니다.")
		}
		text, present, err := a.readBody(fs, body, bodyFile)
		if err != nil {
			return err
		}
		if !present {
			return usageErrorf("--body 또는 --body-file 이 필요합니다.")
		}
		_, s, err := a.settings(g)
		if err != nil {
			return err
		}
		if err := s.requireAuth(); err != nil {
			return err
		}
		c := a.newClient(s)
		// The repositories are looked up only when the comment records a
		// location or links merges, so a plain comment never reads .agb.json.
		var dirs []string
		if location || len(repos) > 0 {
			if dirs, err = locationRepos(repos); err != nil {
				return err
			}
		} else if status == string(model.StatusDone) {
			// Only the merge search needs the repositories here, so an
			// unreadable .agb.json is a warning and the current one is used.
			if dirs, err = locationRepos(nil); err != nil {
				fmt.Fprintf(a.Stderr, "agb: 경고: 저장소 설정을 읽지 못해 현재 저장소로 병합을 찾습니다: %v\n", err)
				dirs = []string{"."}
			}
		}
		if location || len(repos) > 0 {
			loc, err := workLocation(s.ClientHost, dirs)
			if err != nil {
				return err
			}
			text = strings.TrimRight(text, "\n") + "\n\n" + loc
		}
		if isSet(fs, "status") {
			patch := map[string]any{"status": status}
			if isSet(fs, "reason") {
				patch["status_reason"] = reason
			}
			issue, err := c.PatchIssue(ctx, key, patch, "")
			if err != nil {
				return err
			}
			if status == string(model.StatusDone) {
				if merges := a.linkMerges(ctx, c, key, issue, dirs); merges != "" {
					text = strings.TrimRight(text, "\n") + "\n\n" + merges
				}
			}
			if !noGit {
				switch model.IssueStatus(status) {
				case model.StatusDoing:
					a.autoSnapshotIssueStart(ctx, c, key, repos)
				case model.StatusDone, model.StatusReview, model.StatusBacklog, model.StatusCancelled:
					a.autoSnapshotIssueEnd(ctx, c, key, repos)
				}
			}
		}
		resp, err := c.AddComment(ctx, key, text, summary, kind)
		if err != nil {
			return err
		}
		if err := a.emit(g, resp, a.renderActivity); err != nil {
			return err
		}
		if location || len(repos) > 0 {
			a.syncCommentSessionLocation(ctx, c, s.Actor, s.SessionID, dirs[0])
		}
		if status == string(model.StatusDone) {
			a.autoSyncRecords(ctx, c)
		}
		return nil
	},
}

var issueActivityCmd = &command{
	name: "activity", summary: "이슈 활동 기록 (최신 먼저)",
	usage: `사용법: agb issue activity <KEY> [--limit <N>] [--offset <N>]
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("issue activity", g)
		var p client.Page
		fs.IntVar(&p.Limit, "limit", 0, "")
		fs.IntVar(&p.Offset, "offset", 0, "")
		pos, err := parseArgs(fs, args)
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
		resp, err := c.IssueActivity(ctx, key, p)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderActivityList)
	},
}

package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
	pgstore "github.com/wsk0715/agent-board/internal/store/pg"
)

func spanTestSHA(prefix string) string {
	if len(prefix) >= 40 {
		return prefix[:40]
	}
	return prefix + strings.Repeat("0", 40-len(prefix))
}

func TestWorkSpanSQLiteNotImplemented(t *testing.T) {
	e := newEnv(t)
	owner := map[string]string{"X-Actor": "owner"}

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{"GET", "/v1/issues/AAA-1/spans", ""},
		{"POST", "/v1/issues/AAA-1/spans", `{}`},
		{"GET", "/v1/spans/1", ""},
		{"PATCH", "/v1/spans/1", `{"outcome":"completed"}`},
		{"POST", "/v1/spans/1/git", `{}`},
		{"GET", "/v1/epics/AAA-E1/spans", ""},
		{"GET", "/v1/sessions/owner/s1/spans", ""},
		{"GET", "/v1/commits/abcdef1", ""},
	}
	for _, tc := range cases {
		rec := e.do(t, tc.method, tc.path, tc.body, owner)
		wantErr(t, rec, http.StatusNotImplemented, "not_implemented", "postgres_required")
	}
}

func TestPGAPIWorkSpansEndToEnd(t *testing.T) {
	a := newPGActorHarness(t)

	claudeTok := a.issueAgentToken(t, "claude", "host-claude", "owner")
	codexTok := a.issueAgentToken(t, "codex", "host-codex", "boss")

	claudeHdr := func(sess, modelName string) map[string]string {
		h := map[string]string{
			"Authorization": "Bearer " + claudeTok.Secret,
			"X-Actor":       "claude",
			"X-Session-Id":  sess,
			"X-Client-Host": "host-claude",
		}
		if modelName != "" {
			h["X-Model"] = modelName
		}
		return h
	}
	codexHdr := func(sess, modelName string) map[string]string {
		h := map[string]string{
			"Authorization": "Bearer " + codexTok.Secret,
			"X-Actor":       "codex",
			"X-Session-Id":  sess,
			"X-Client-Host": "host-codex",
		}
		if modelName != "" {
			h["X-Model"] = modelName
		}
		return h
	}
	ownerHdr := map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "owner",
		"X-Session-Id":  "s-owner",
		"X-Client-Host": "host-owner",
	}

	// Setup project, epic, and issue.
	if rec := a.do(t, "POST", "/v1/projects", `{"key":"WSP","name":"Work Span API"}`, ownerHdr); rec.Code != http.StatusCreated {
		t.Fatalf("create project = %d %s", rec.Code, rec.Body.String())
	}
	rec := a.do(t, "POST", "/v1/projects/WSP/epics", `{"key":"WSP-E1","title":"Epic Rollup"}`, ownerHdr)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create epic = %d %s", rec.Code, rec.Body.String())
	}
	var ep model.Epic
	decodeJSON(t, rec, &ep)

	validBody := "## 배경\nHTTP 통합 테스트\n\n## 할 일\n작업 구간 검증\n\n## 완료 조건\n응답 확인\n"
	issPayload, _ := json.Marshal(map[string]any{
		"title": "Span tracked issue", "body": validBody, "type": "feature", "priority": "P1", "epic_id": ep.ID,
	})
	rec = a.do(t, "POST", "/v1/projects/WSP/issues", string(issPayload), ownerHdr)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create issue = %d %s", rec.Code, rec.Body.String())
	}
	var iss model.Issue
	decodeJSON(t, rec, &iss)

	// 1. Invalid X-Model header rejected with 422 validation_failed / invalid_format.
	rec = a.do(t, "POST", "/v1/issues/"+iss.Key+"/spans", `{}`, claudeHdr("s-1", strings.Repeat("m", 129)))
	wantErr(t, rec, http.StatusUnprocessableEntity, "validation_failed", "invalid_format")

	// 2. X-Model priority: body model overrides X-Model header.
	rec = a.do(t, "POST", "/v1/issues/"+iss.Key+"/spans", `{"model":"body-model-1"}`, claudeHdr("s-1", "header-model-1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("start span1 = %d %s", rec.Code, rec.Body.String())
	}
	var sp1 model.WorkSpan
	decodeJSON(t, rec, &sp1)
	if !sp1.Active || sp1.Model == nil || *sp1.Model != "body-model-1" {
		t.Fatalf("sp1 = %+v", sp1)
	}

	// Duplicate open span for same session returns 409 conflict / span_already_open.
	rec = a.do(t, "POST", "/v1/issues/"+iss.Key+"/spans", `{}`, claudeHdr("s-1", "header-model-1"))
	wantErr(t, rec, http.StatusConflict, "conflict", "span_already_open")

	// Parallel open span for codex uses X-Model header fallback.
	rec = a.do(t, "POST", "/v1/issues/"+iss.Key+"/spans", fmt.Sprintf(`{"parent_span_id":%d}`, sp1.ID), codexHdr("s-2", "header-model-2"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("start span2 = %d %s", rec.Code, rec.Body.String())
	}
	var sp2 model.WorkSpan
	decodeJSON(t, rec, &sp2)
	if !sp2.Active || sp2.Model == nil || *sp2.Model != "header-model-2" || sp2.ParentSpanID == nil || *sp2.ParentSpanID != sp1.ID {
		t.Fatalf("sp2 = %+v", sp2)
	}

	// 3. Cross-agent PATCH /v1/spans/{id} and POST /v1/spans/{id}/git blocked with 403 forbidden.
	rec = a.do(t, "PATCH", fmt.Sprintf("/v1/spans/%d", sp1.ID), `{"outcome":"completed"}`, codexHdr("s-2", ""))
	wantErr(t, rec, http.StatusForbidden, "forbidden", "not_span_owner")

	gitBody := fmt.Sprintf(`{"kind":"work","repo_id":"github.com/example/repo","branch":"feat/a","base_sha":"%s"}`, spanTestSHA("1111111"))
	rec = a.do(t, "POST", fmt.Sprintf("/v1/spans/%d/git", sp1.ID), gitBody, codexHdr("s-2", ""))
	wantErr(t, rec, http.StatusForbidden, "forbidden", "not_span_owner")

	// 4. Privacy & format validation 422 checks.
	badGitPayloads := []string{
		fmt.Sprintf(`{"kind":"work","repo_id":"/home/user/repo","branch":"main","base_sha":"%s"}`, spanTestSHA("1111111")),
		fmt.Sprintf(`{"kind":"work","repo_id":"~/repo","branch":"main","base_sha":"%s"}`, spanTestSHA("1111111")),
		fmt.Sprintf(`{"kind":"work","repo_id":"https://secret:pass@github.com/org/repo.git","branch":"main","base_sha":"%s"}`, spanTestSHA("1111111")),
		`{"kind":"work","repo_id":"github.com/org/repo","branch":"main","base_sha":"not-a-sha"}`,
		fmt.Sprintf(`{"kind":"work","repo_id":"github.com/org/repo","branch":"main","base_sha":"%s","commits":[{"sha":"%s","subject":"line1\nline2","files_changed":1}]}`,
			spanTestSHA("1111111"), spanTestSHA("2222222")),
	}
	for _, payload := range badGitPayloads {
		rec = a.do(t, "POST", fmt.Sprintf("/v1/spans/%d/git", sp1.ID), payload, claudeHdr("s-1", ""))
		wantErr(t, rec, http.StatusUnprocessableEntity, "validation_failed", "invalid_format")
	}

	// 5. Record valid Git range with commits on sp1, then end sp1, then record merged range on ended sp1.
	c1SHA := spanTestSHA("a1b2c3d")
	rec = a.do(t, "POST", fmt.Sprintf("/v1/spans/%d/git", sp1.ID), fmt.Sprintf(`{
		"kind":"work",
		"repo_id":"https://github.com/example/repo.git",
		"branch":"feat/span-api",
		"base_sha":"%s",
		"head_sha":"%s",
		"commits":[{"sha":"%s","subject":"feat: implement span api","files_changed":3}]
	}`, spanTestSHA("1111111"), c1SHA, c1SHA), claudeHdr("s-1", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("record git work = %d %s", rec.Code, rec.Body.String())
	}
	var rng model.WorkSpanGitRange
	decodeJSON(t, rec, &rng)
	if rng.RepoID != "github.com/example/repo" || rng.CommitCount != 1 || len(rng.Commits) != 1 {
		t.Fatalf("rng = %+v", rng)
	}

	// End sp1 by owner session; re-end returns 409 conflict / span_already_ended.
	rec = a.do(t, "PATCH", fmt.Sprintf("/v1/spans/%d", sp1.ID), `{"outcome":"completed","summary":"done"}`, claudeHdr("s-1", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("end sp1 = %d %s", rec.Code, rec.Body.String())
	}
	rec = a.do(t, "PATCH", fmt.Sprintf("/v1/spans/%d", sp1.ID), `{"outcome":"completed"}`, claudeHdr("s-1", ""))
	wantErr(t, rec, http.StatusConflict, "conflict", "span_already_ended")

	// User actor can end codex's span (sp2).
	rec = a.do(t, "PATCH", fmt.Sprintf("/v1/spans/%d", sp2.ID), `{"outcome":"handed_off"}`, ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("user end sp2 = %d %s", rec.Code, rec.Body.String())
	}

	// 6. GET /v1/spans/{id}, /v1/issues/{key}/spans, /v1/epics/{key}/spans, /v1/sessions/{actor}/{session}/spans, /v1/commits/{sha}.
	rec = a.do(t, "GET", fmt.Sprintf("/v1/spans/%d", sp1.ID), "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("get span = %d %s", rec.Code, rec.Body.String())
	}
	var gotSp1 model.WorkSpan
	decodeJSON(t, rec, &gotSp1)
	if len(gotSp1.GitRanges) != 1 || len(gotSp1.GitRanges[0].Commits) != 1 {
		t.Fatalf("gotSp1 = %+v", gotSp1)
	}

	rec = a.do(t, "GET", "/v1/issues/"+iss.Key+"/spans", "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("list issue spans = %d %s", rec.Code, rec.Body.String())
	}
	var issueSpanEnv struct {
		Items []model.WorkSpan `json:"items"`
		Total int              `json:"total"`
	}
	decodeJSON(t, rec, &issueSpanEnv)
	if issueSpanEnv.Total != 2 || len(issueSpanEnv.Items) != 2 {
		t.Fatalf("issue spans = %+v", issueSpanEnv)
	}

	rec = a.do(t, "GET", "/v1/epics/"+ep.Key+"/spans", "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("list epic spans = %d %s", rec.Code, rec.Body.String())
	}
	var epicSpanEnv struct {
		Items []pgstore.EpicWorkSpan `json:"items"`
		Total int                    `json:"total"`
	}
	decodeJSON(t, rec, &epicSpanEnv)
	if epicSpanEnv.Total != 2 || epicSpanEnv.Items[0].IssueKey != iss.Key || epicSpanEnv.Items[0].IssueTitle != "Span tracked issue" {
		t.Fatalf("epic spans = %+v", epicSpanEnv)
	}

	rec = a.do(t, "GET", "/v1/sessions/claude/s-1/spans", "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("list session spans = %d %s", rec.Code, rec.Body.String())
	}
	var sessSpanEnv struct {
		Items []model.WorkSpan `json:"items"`
		Total int              `json:"total"`
	}
	decodeJSON(t, rec, &sessSpanEnv)
	if sessSpanEnv.Total != 1 || sessSpanEnv.Items[0].ID != sp1.ID {
		t.Fatalf("session spans = %+v", sessSpanEnv)
	}

	// 7-char SHA prefix reverse lookup.
	rec = a.do(t, "GET", "/v1/commits/a1b2c3d?repo=github.com/example/repo", "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("lookup commit = %d %s", rec.Code, rec.Body.String())
	}
	var commitEnv struct {
		SHA   string                    `json:"sha"`
		Items []model.CommitAttribution `json:"items"`
		Total int                       `json:"total"`
	}
	decodeJSON(t, rec, &commitEnv)
	if commitEnv.Total != 1 || commitEnv.Items[0].Issue != iss.Key || commitEnv.Items[0].EpicKey == nil || *commitEnv.Items[0].EpicKey != ep.Key {
		t.Fatalf("commit lookup = %+v", commitEnv)
	}
	// Missing commit -> 404, invalid short SHA -> 422.
	rec = a.do(t, "GET", "/v1/commits/9999999", "", ownerHdr)
	wantErr(t, rec, http.StatusNotFound, "not_found", "")
	rec = a.do(t, "GET", "/v1/commits/abc", "", ownerHdr)
	wantErr(t, rec, http.StatusUnprocessableEntity, "validation_failed", "invalid_format")

	// 7. Issue counts reflected in GET /v1/issues/{key}.
	rec = a.do(t, "GET", "/v1/issues/"+iss.Key, "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("get issue = %d %s", rec.Code, rec.Body.String())
	}
	var gotIss model.Issue
	decodeJSON(t, rec, &gotIss)
	if gotIss.WorkSpanCount != 2 || gotIss.GitCommitCount != 1 {
		t.Fatalf("issue counts = (%d, %d), want (2, 1)", gotIss.WorkSpanCount, gotIss.GitCommitCount)
	}

	// 8. Actor lifecycle on span endpoints: unregistered actor auto-registers (200), inactive actor -> 403.
	rec = a.do(t, "GET", "/v1/issues/"+iss.Key+"/spans", "", map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "ghost",
		"X-Session-Id":  "s-ghost",
		"X-Client-Host": "host-ghost",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("unregistered actor GET spans = %d %s, want 200", rec.Code, rec.Body.String())
	}
	ghostActor, err := a.pg.GetActor(t.Context(), "ghost")
	if err != nil {
		t.Fatalf("auto-registered ghost actor lookup: %v", err)
	}
	if ghostActor.Kind != model.ActorAgent || !ghostActor.Active {
		t.Fatalf("auto-registered ghost actor = %+v, want active agent", ghostActor)
	}

	if rec := a.do(t, "PATCH", "/v1/actors/codex", `{"active":false}`, ownerHdr); rec.Code != http.StatusOK {
		t.Fatalf("deactivate codex = %d %s", rec.Code, rec.Body.String())
	}
	rec = a.do(t, "GET", "/v1/issues/"+iss.Key+"/spans", "", codexHdr("s-2", ""))
	wantErr(t, rec, http.StatusForbidden, "forbidden", model.ReasonActorInactive)
}

func TestPGAPIWorkSpanSSEEvents(t *testing.T) {
	a := newPGActorHarness(t)
	srv := httptest.NewServer(a.h)
	t.Cleanup(srv.Close)

	claudeTok := a.issueAgentToken(t, "claude", "host-claude", "owner")
	ownerHdr := map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "owner",
		"X-Session-Id":  "s-owner",
		"X-Client-Host": "host-owner",
	}
	claudeHdr := map[string]string{
		"Authorization": "Bearer " + claudeTok.Secret,
		"X-Actor":       "claude",
		"X-Session-Id":  "s-sse",
		"X-Client-Host": "host-claude",
		"X-Model":       "sse-model",
	}

	if rec := a.do(t, "POST", "/v1/projects", `{"key":"SSE","name":"Span SSE"}`, ownerHdr); rec.Code != http.StatusCreated {
		t.Fatalf("create project = %d %s", rec.Code, rec.Body.String())
	}
	rec := a.do(t, "POST", "/v1/projects/SSE/issues", `{"title":"SSE issue","body":"body","type":"feature","priority":"P1"}`, ownerHdr)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create issue = %d %s", rec.Code, rec.Body.String())
	}
	var iss model.Issue
	decodeJSON(t, rec, &iss)

	resp, cancel := openStream(t, srv.URL, "/v1/events/stream?project=SSE&kind=span.started,span.git_recorded,span.ended", ownerHdr)
	defer cancel()
	defer resp.Body.Close()

	// Trigger span.started, span.git_recorded, span.ended.
	rec = a.do(t, "POST", "/v1/issues/"+iss.Key+"/spans", `{}`, claudeHdr)
	if rec.Code != http.StatusCreated {
		t.Fatalf("start span = %d %s", rec.Code, rec.Body.String())
	}
	var sp model.WorkSpan
	decodeJSON(t, rec, &sp)

	rec = a.do(t, "POST", fmt.Sprintf("/v1/spans/%d/git", sp.ID), fmt.Sprintf(
		`{"kind":"work","repo_id":"local:sample-repo","branch":"main","base_sha":"%s"}`, spanTestSHA("1234567"),
	), claudeHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("record git = %d %s", rec.Code, rec.Body.String())
	}
	rec = a.do(t, "PATCH", fmt.Sprintf("/v1/spans/%d", sp.ID), `{"outcome":"completed"}`, claudeHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("end span = %d %s", rec.Code, rec.Body.String())
	}

	// Read 3 SSE events with a timeout.
	gotKinds := make([]string, 0, 3)
	doneCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			line := sc.Text()
			if kind, ok := strings.CutPrefix(line, "event: "); ok {
				gotKinds = append(gotKinds, kind)
				if len(gotKinds) == 3 {
					doneCh <- nil
					return
				}
			}
		}
		doneCh <- sc.Err()
	}()

	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("SSE read error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for span.* SSE events, got %v", gotKinds)
	}

	want := []string{model.EventSpanStarted, model.EventSpanGitRecorded, model.EventSpanEnded}
	for i := range want {
		if gotKinds[i] != want[i] {
			t.Fatalf("SSE event[%d] = %q, want %q (all=%v)", i, gotKinds[i], want[i], gotKinds)
		}
	}
}

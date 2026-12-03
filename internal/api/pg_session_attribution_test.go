package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestPGAPISessionAttributionClaimsAndRecordsSessionFilter(t *testing.T) {
	a := newPGActorHarness(t)

	// Issue agent tokens for claude (approved by owner) and codex (approved by boss).
	claudeTok := a.issueAgentToken(t, "claude", "host-claude", "owner")
	codexTok := a.issueAgentToken(t, "codex", "host-codex", "boss")

	claudeHdr := func(sess string) map[string]string {
		return map[string]string{
			"Authorization": "Bearer " + claudeTok.Secret,
			"X-Actor":       "claude",
			"X-Session-Id":  sess,
			"X-Client-Host": "host-claude",
		}
	}
	codexHdr := func(sess string) map[string]string {
		return map[string]string{
			"Authorization": "Bearer " + codexTok.Secret,
			"X-Actor":       "codex",
			"X-Session-Id":  sess,
			"X-Client-Host": "host-codex",
		}
	}
	ownerHdr := map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "owner",
		"X-Session-Id":  "s-owner",
		"X-Client-Host": "host-owner",
	}

	// 1. Project created by claude/s-c1 -> created_session has user_id="owner".
	rec := a.do(t, "POST", "/v1/projects", `{"key":"SAT","name":"Session Attribution"}`, claudeHdr("s-c1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create project = %d %s", rec.Code, rec.Body.String())
	}
	var proj model.Project
	decodeJSON(t, rec, &proj)
	if proj.CreatedSession == nil || proj.CreatedSession.Actor != "claude" || proj.CreatedSession.SessionID != "s-c1" ||
		proj.CreatedSession.Host != "host-claude" || proj.CreatedSession.UserID == nil || *proj.CreatedSession.UserID != "owner" || proj.CreatedSession.Stale {
		t.Fatalf("project created_session = %+v", proj.CreatedSession)
	}

	// 2. Epic & milestone attribution.
	rec = a.do(t, "POST", "/v1/projects/SAT/epics", `{"key":"SAT-E1","title":"Epic A"}`, claudeHdr("s-c1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create epic = %d %s", rec.Code, rec.Body.String())
	}
	var ep model.Epic
	decodeJSON(t, rec, &ep)
	if ep.CreatedSession == nil || ep.CreatedSession.SessionID != "s-c1" || ep.CreatedSession.UserID == nil || *ep.CreatedSession.UserID != "owner" {
		t.Fatalf("epic created_session = %+v", ep.CreatedSession)
	}

	rec = a.do(t, "POST", "/v1/projects/SAT/milestones", `{"name":"M1","status":"planned"}`, claudeHdr("s-c1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create milestone = %d %s", rec.Code, rec.Body.String())
	}
	var ms model.Milestone
	decodeJSON(t, rec, &ms)
	if ms.CreatedSession == nil || ms.CreatedSession.SessionID != "s-c1" {
		t.Fatalf("milestone created_session = %+v", ms.CreatedSession)
	}

	// 3. Create issue, move to doing (auto-claim), verify 409 claimed from codex/s-x1, comment, then done.
	validBody := "## 배경\nHTTP 통합 테스트\n\n## 할 일\n세션 귀속과 점유 확인\n\n## 완료 조건\n응답 확인\n"
	createIssuePayload, _ := json.Marshal(map[string]any{
		"title": "Tracked work", "body": validBody, "type": "feature", "priority": "P1",
	})
	rec = a.do(t, "POST", "/v1/projects/SAT/issues", string(createIssuePayload), claudeHdr("s-c1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create issue = %d %s", rec.Code, rec.Body.String())
	}
	var iss model.Issue
	decodeJSON(t, rec, &iss)
	if iss.CreatedSession == nil || iss.CreatedSession.SessionID != "s-c1" ||
		iss.CreatedSession.UserID == nil || *iss.CreatedSession.UserID != "owner" {
		t.Fatalf("issue created_session = %+v", iss.CreatedSession)
	}

	// PATCH status -> doing auto-acquires claim for claude/s-c1.
	rec = a.do(t, "PATCH", "/v1/issues/"+iss.Key, `{"status":"doing"}`, claudeHdr("s-c1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch doing = %d %s", rec.Code, rec.Body.String())
	}
	var issDoing model.Issue
	decodeJSON(t, rec, &issDoing)
	if issDoing.ClaimedSession == nil || issDoing.ClaimedSession.Actor != "claude" || issDoing.ClaimedSession.SessionID != "s-c1" {
		t.Fatalf("claimed_session = %+v", issDoing.ClaimedSession)
	}
	if issDoing.LastWorkedSession == nil || issDoing.LastWorkedSession.SessionID != "s-c1" {
		t.Fatalf("last_worked_session = %+v", issDoing.LastWorkedSession)
	}

	// Second active agent session gets HTTP 409 code="claimed" details[].reason="claimed".
	rec = a.do(t, "PATCH", "/v1/issues/"+iss.Key, `{"status":"doing"}`, codexHdr("s-x1"))
	wantErr(t, rec, http.StatusConflict, "claimed", "claimed")

	// AddComment by codex/s-x1 while issue is doing updates updated_session and last_worked_session.
	rec = a.do(t, "POST", "/v1/issues/"+iss.Key+"/comments", `{"body":"review note"}`, codexHdr("s-x1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("add comment = %d %s", rec.Code, rec.Body.String())
	}
	var act model.Activity
	decodeJSON(t, rec, &act)
	if act.UserID == nil || *act.UserID != "boss" {
		t.Fatalf("comment activity user_id = %v, want boss", act.UserID)
	}
	rec = a.do(t, "GET", "/v1/issues/"+iss.Key, "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("get issue = %d %s", rec.Code, rec.Body.String())
	}
	var issAfterComment model.Issue
	decodeJSON(t, rec, &issAfterComment)
	if issAfterComment.UpdatedSession == nil || issAfterComment.UpdatedSession.Actor != "codex" || issAfterComment.UpdatedSession.SessionID != "s-x1" {
		t.Fatalf("after comment updated_session = %+v", issAfterComment.UpdatedSession)
	}
	if issAfterComment.LastWorkedSession == nil || issAfterComment.LastWorkedSession.SessionID != "s-x1" {
		t.Fatalf("after comment last_worked_session = %+v", issAfterComment.LastWorkedSession)
	}

	// Session derived fields: claude/s-c1 has active claim on iss.Key, LastProject=SAT, and LocationConflicts with codex/s-x1.
	locBody := `{"location":{"repo_remote":"https://example.com/org/repo.git","branch":"feat/shared"}}`
	if r := a.do(t, "PATCH", "/v1/sessions/claude/s-c1", locBody, claudeHdr("s-c1")); r.Code != http.StatusOK {
		t.Fatalf("patch session claude = %d %s", r.Code, r.Body.String())
	}
	if r := a.do(t, "PATCH", "/v1/sessions/codex/s-x1", locBody, codexHdr("s-x1")); r.Code != http.StatusOK {
		t.Fatalf("patch session codex = %d %s", r.Code, r.Body.String())
	}
	rec = a.do(t, "GET", "/v1/sessions/claude/s-c1", "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("get session = %d %s", rec.Code, rec.Body.String())
	}
	var sess model.Session
	decodeJSON(t, rec, &sess)
	if sess.ID <= 0 || sess.UserID == nil || *sess.UserID != "owner" {
		t.Fatalf("session id/user_id = (%d, %v)", sess.ID, sess.UserID)
	}
	if sess.LastProject == nil || *sess.LastProject != "SAT" {
		t.Fatalf("session last_project = %v, want SAT", sess.LastProject)
	}
	if sess.Issue == nil || *sess.Issue != iss.Key {
		t.Fatalf("session effective issue = %v, want %s", sess.Issue, iss.Key)
	}
	if len(sess.LocationConflicts) != 1 || sess.LocationConflicts[0] != (model.SessionRef{Actor: "codex", SessionID: "s-x1"}) {
		t.Fatalf("session location_conflicts = %+v, want [codex/s-x1]", sess.LocationConflicts)
	}

	// Done transition releases open claim with outcome=done and records completed_session.
	rec = a.do(t, "PATCH", "/v1/issues/"+iss.Key, `{"status":"done"}`, claudeHdr("s-c1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch done = %d %s", rec.Code, rec.Body.String())
	}
	var issDone model.Issue
	decodeJSON(t, rec, &issDone)
	if issDone.ClaimedSession != nil {
		t.Fatalf("claimed_session should be nil after done, got %+v", issDone.ClaimedSession)
	}
	if issDone.CompletedSession == nil || issDone.CompletedSession.SessionID != "s-c1" {
		t.Fatalf("completed_session = %+v, want s-c1", issDone.CompletedSession)
	}

	// 4. Spec upsert + revisions.
	rec = a.do(t, "PUT", "/v1/projects/SAT/specs/api-spec", `{"title":"API Spec","kind":"spec","content":"# Spec\nBody\n","change_summary":"v1"}`, claudeHdr("s-c1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upsert spec = %d %s", rec.Code, rec.Body.String())
	}
	var specResp struct {
		ID             int64                 `json:"id"`
		CreatedSession *model.SessionSummary `json:"created_session"`
		UpdatedSession *model.SessionSummary `json:"updated_session"`
	}
	decodeJSON(t, rec, &specResp)
	if specResp.CreatedSession == nil || specResp.CreatedSession.SessionID != "s-c1" ||
		specResp.CreatedSession.UserID == nil || *specResp.CreatedSession.UserID != "owner" {
		t.Fatalf("spec response created_session = %+v", specResp.CreatedSession)
	}
	rec = a.do(t, "GET", "/v1/projects/SAT/specs/api-spec/revisions", "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("spec revisions = %d %s", rec.Code, rec.Body.String())
	}
	var revList struct {
		Items []model.SpecRevision `json:"items"`
	}
	decodeJSON(t, rec, &revList)
	if len(revList.Items) != 1 || revList.Items[0].UserID == nil || *revList.Items[0].UserID != "owner" {
		t.Fatalf("spec revisions = %+v", revList.Items)
	}

	// 5. Records + GET /v1/projects/{key}/records?session= filter.
	rec = a.do(t, "POST", "/v1/projects/SAT/records",
		`{"name":"2026-12-01-1000-decision-one.md","kind":"decision","title":"Decision 1","content":"# D1\n"}`, claudeHdr("s-c1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create record 1 = %d %s", rec.Code, rec.Body.String())
	}
	var rec1Resp struct {
		ID             int64                 `json:"id"`
		CreatedSession *model.SessionSummary `json:"created_session"`
	}
	decodeJSON(t, rec, &rec1Resp)
	if rec1Resp.CreatedSession == nil || rec1Resp.CreatedSession.SessionID != "s-c1" {
		t.Fatalf("record 1 created_session = %+v", rec1Resp.CreatedSession)
	}

	rec = a.do(t, "POST", "/v1/projects/SAT/records",
		`{"name":"2026-12-01-1001-decision-two.md","kind":"decision","title":"Decision 2","content":"# D2\n"}`, codexHdr("s-x1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create record 2 = %d %s", rec.Code, rec.Body.String())
	}
	var rec2Resp struct {
		ID int64 `json:"id"`
	}
	decodeJSON(t, rec, &rec2Resp)

	// Filter by bare session_id.
	rec = a.do(t, "GET", "/v1/projects/SAT/records?session=s-c1", "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("list records ?session=s-c1 = %d %s", rec.Code, rec.Body.String())
	}
	var recList struct {
		Items []model.RecordSummary `json:"items"`
		Total int                   `json:"total"`
	}
	decodeJSON(t, rec, &recList)
	if recList.Total != 1 || len(recList.Items) != 1 || recList.Items[0].Name != "2026-12-01-1000-decision-one.md" ||
		recList.Items[0].CreatedSession == nil || recList.Items[0].CreatedSession.SessionID != "s-c1" {
		t.Fatalf("records?session=s-c1 = %+v", recList)
	}

	// Filter by <actor>/<session_id>.
	rec = a.do(t, "GET", "/v1/projects/SAT/records?session=codex/s-x1", "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("list records ?session=codex/s-x1 = %d %s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, rec, &recList)
	if recList.Total != 1 || len(recList.Items) != 1 || recList.Items[0].Name != "2026-12-01-1001-decision-two.md" {
		t.Fatalf("records?session=codex/s-x1 = %+v", recList)
	}

	// Invalid session query returns 400 invalid_query.
	rec = a.do(t, "GET", "/v1/projects/SAT/records?session=-bad", "", ownerHdr)
	wantErr(t, rec, http.StatusBadRequest, "bad_request", "invalid_query")

	// 6. Edges: POST /v1/edges + DELETE /v1/edges/{id} attribution.
	edgePayload := fmt.Sprintf(`{"project":"SAT","source_type":"record","source_id":%d,"target_type":"record","target_id":%d,"kind":"related"}`, rec2Resp.ID, rec1Resp.ID)
	rec = a.do(t, "POST", "/v1/edges", edgePayload, claudeHdr("s-c1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create edge = %d %s", rec.Code, rec.Body.String())
	}
	var edge model.Edge
	decodeJSON(t, rec, &edge)
	if edge.CreatedBy == nil || *edge.CreatedBy != "claude" || edge.CreatedSession == nil || edge.CreatedSession.SessionID != "s-c1" {
		t.Fatalf("created edge attribution = by:%v sess:%+v", edge.CreatedBy, edge.CreatedSession)
	}
	rec = a.do(t, "DELETE", fmt.Sprintf("/v1/edges/%d", edge.ID), "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove edge = %d %s", rec.Code, rec.Body.String())
	}
	var removedEdge model.Edge
	decodeJSON(t, rec, &removedEdge)
	if removedEdge.DecidedSession == nil || removedEdge.DecidedSession.Actor != "owner" || removedEdge.DecidedSession.SessionID != "s-owner" {
		t.Fatalf("removed edge decided_session = %+v", removedEdge.DecidedSession)
	}

	// 7. Messages: create, ack, delete attribution.
	rec = a.do(t, "POST", "/v1/projects/SAT/messages", `{"to":"codex","title":"Ping","body":"Hello","ttl":"1h"}`, claudeHdr("s-c1"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create message = %d %s", rec.Code, rec.Body.String())
	}
	var msg model.Message
	decodeJSON(t, rec, &msg)
	if msg.UserID == nil || *msg.UserID != "owner" {
		t.Fatalf("message user_id = %v, want owner", msg.UserID)
	}
	rec = a.do(t, "POST", fmt.Sprintf("/v1/messages/%d/ack", msg.ID), `{"reader":"codex"}`, codexHdr("s-x1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("ack message = %d %s", rec.Code, rec.Body.String())
	}
	var mr model.MessageRead
	decodeJSON(t, rec, &mr)
	if mr.UserID == nil || *mr.UserID != "boss" || mr.ReadHost != "host-codex" {
		t.Fatalf("message_read = %+v", mr)
	}
	rec = a.do(t, "DELETE", fmt.Sprintf("/v1/messages/%d", msg.ID), "", ownerHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete message = %d %s", rec.Code, rec.Body.String())
	}
	var delMsg model.Message
	decodeJSON(t, rec, &delMsg)
	if delMsg.DeletedSession == nil || delMsg.DeletedSession.SessionID != "s-owner" ||
		delMsg.DeletedHost == nil || *delMsg.DeletedHost != "host-owner" {
		t.Fatalf("deleted message attribution = sess:%+v host:%v", delMsg.DeletedSession, delMsg.DeletedHost)
	}
}

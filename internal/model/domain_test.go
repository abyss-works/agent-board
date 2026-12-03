package model

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestValidateUTF8Text(t *testing.T) {
	if err := ValidateUTF8TextString("안녕하세요 # markdown\n"); err != nil {
		t.Fatalf("valid utf8: %v", err)
	}
	if err := ValidateUTF8TextBytes([]byte(strings.Repeat("a", MaxDocumentBytes))); err != nil {
		t.Fatalf("exact 2 MiB: %v", err)
	}
	if err := ValidateUTF8TextBytes([]byte(strings.Repeat("a", MaxDocumentBytes+1))); !errors.Is(err, ErrPayloadTooLarge) {
		t.Errorf("over 2 MiB = %v, want ErrPayloadTooLarge", err)
	}
	if err := ValidateUTF8TextBytes([]byte{0xff, 0xfe, 0x01}); !errors.Is(err, ErrInvalidUTF8) {
		t.Errorf("invalid utf8 = %v, want ErrInvalidUTF8", err)
	}
	if err := ValidateUTF8TextString("hello\x00world"); !errors.Is(err, ErrBinaryPayload) {
		t.Errorf("nul byte = %v, want ErrBinaryPayload", err)
	}
}

func TestDomainEnumsAndGlobalScope(t *testing.T) {
	if GlobalProjectID != 0 || GlobalProjectKey != "GLOBAL" {
		t.Fatalf("global constants = (%d, %q)", GlobalProjectID, GlobalProjectKey)
	}
	if _, ok := ParseScopeKind("global"); !ok {
		t.Error("ParseScopeKind(global) failed")
	}
	if _, ok := ParseScopeKind("project"); !ok {
		t.Error("ParseScopeKind(project) failed")
	}
	if _, ok := ParseScopeKind("other"); ok {
		t.Error("ParseScopeKind(other) succeeded")
	}
	for _, s := range []string{"planned", "active", "closed", "deleted"} {
		if _, ok := ParseMilestoneStageStatus(s); !ok {
			t.Errorf("ParseMilestoneStageStatus(%q) failed", s)
		}
	}
	got, err := ExpandMilestoneStageStatuses("all")
	if err != nil || len(got) != 4 {
		t.Errorf("ExpandMilestoneStageStatuses(all) = %v, %v", got, err)
	}
	for _, k := range []string{"supersedes", "about", "depends_on", "related"} {
		if _, ok := ParseEdgeKind(k); !ok {
			t.Errorf("ParseEdgeKind(%q) failed", k)
		}
	}
	for _, o := range []string{"explicit", "inferred"} {
		if _, ok := ParseEdgeOrigin(o); !ok {
			t.Errorf("ParseEdgeOrigin(%q) failed", o)
		}
	}
	for _, st := range []string{"confirmed", "candidate", "rejected", "removed"} {
		if _, ok := ParseEdgeStatus(st); !ok {
			t.Errorf("ParseEdgeStatus(%q) failed", st)
		}
	}
}

func TestSessionSummaryAndAttributionModels(t *testing.T) {
	if ReasonActorNotRegistered != "actor_not_registered" ||
		ReasonActorInactive != "actor_inactive" ||
		ReasonProtected != "protected" {
		t.Fatalf("unexpected reason constants: %q %q %q", ReasonActorNotRegistered, ReasonActorInactive, ReasonProtected)
	}

	userID := "owner"
	role := "main"
	ss := &SessionSummary{
		ID:        42,
		Actor:     "claude",
		SessionID: "sess-42",
		Host:      "workstation",
		UserID:    &userID,
		Role:      &role,
		Stale:     false,
	}
	raw, err := json.Marshal(ss)
	if err != nil {
		t.Fatalf("marshal SessionSummary: %v", err)
	}
	var decoded SessionSummary
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal SessionSummary: %v", err)
	}
	if !reflect.DeepEqual(decoded, *ss) {
		t.Fatalf("SessionSummary round-trip = %+v, want %+v", decoded, *ss)
	}

	// Minimal SessionSummary omits nil user_id and role.
	minRaw, err := json.Marshal(SessionSummary{ID: 1, Actor: "codex", SessionID: "s1", Host: "unknown", Stale: true})
	if err != nil {
		t.Fatalf("marshal minimal SessionSummary: %v", err)
	}
	if strings.Contains(string(minRaw), `"user_id"`) || strings.Contains(string(minRaw), `"role"`) {
		t.Errorf("minimal SessionSummary should omit nil user_id/role: %s", minRaw)
	}

	// Actor JSON keeps active boolean and omits nil updated_at/updated_by.
	now := NewTime(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	actRaw, err := json.Marshal(Actor{ID: "claude", Kind: ActorAgent, Active: true})
	if err != nil {
		t.Fatalf("marshal Actor: %v", err)
	}
	if !strings.Contains(string(actRaw), `"active":true`) || strings.Contains(string(actRaw), `"updated_at"`) || strings.Contains(string(actRaw), `"updated_by"`) {
		t.Errorf("Actor JSON = %s", actRaw)
	}
	actFullRaw, err := json.Marshal(Actor{ID: "claude", Kind: ActorAgent, Active: false, UpdatedAt: &now, UpdatedBy: &userID})
	if err != nil {
		t.Fatalf("marshal full Actor: %v", err)
	}
	if !strings.Contains(string(actFullRaw), `"active":false`) || !strings.Contains(string(actFullRaw), `"updated_by":"owner"`) {
		t.Errorf("full Actor JSON = %s", actFullRaw)
	}

	// Issue.Summary copies all SessionSummary attribution fields.
	iss := Issue{
		Key:                  "DEMO-1",
		Project:              "DEMO",
		Number:               1,
		Title:                "Attribution test",
		CreatedSession:       ss,
		UpdatedSession:       ss,
		ClaimedSession:       ss,
		LastWorkedSession:    ss,
		CompletedSession:     ss,
		StatusChangedSession: ss,
		VerifiedSession:      ss,
	}
	sum := iss.Summary()
	if sum.CreatedSession != ss || sum.UpdatedSession != ss || sum.ClaimedSession != ss ||
		sum.LastWorkedSession != ss || sum.CompletedSession != ss ||
		sum.StatusChangedSession != ss || sum.VerifiedSession != ss {
		t.Fatalf("Issue.Summary() did not copy all session summaries: %+v", sum)
	}

	// Nil attribution fields are omitted for backward-compatible JSON.
	projRaw, err := json.Marshal(Project{Key: "DEMO", Name: "Demo", Status: ProjectActive})
	if err != nil {
		t.Fatalf("marshal Project: %v", err)
	}
	if strings.Contains(string(projRaw), "created_session") || strings.Contains(string(projRaw), "updated_session") {
		t.Errorf("Project with nil sessions should omit attribution keys: %s", projRaw)
	}
	edgeRaw, err := json.Marshal(Edge{ID: 1, SourceType: GraphNodeRecord, SourceID: 1, Kind: EdgeKindAbout, Origin: EdgeOriginExplicit, Status: EdgeStatusConfirmed})
	if err != nil {
		t.Fatalf("marshal Edge: %v", err)
	}
	if strings.Contains(string(edgeRaw), "created_session") || strings.Contains(string(edgeRaw), "decided_session") || strings.Contains(string(edgeRaw), "created_by") {
		t.Errorf("Edge with nil attribution should omit attribution keys: %s", edgeRaw)
	}
}

package client

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestRecordArchiveAndUnarchiveRequests(t *testing.T) {
	rec := newRecorder(t)
	rec.reply = `{"id":10,"project":"DEMO","name":"note.md","archived":true}`

	if _, err := rec.client().ArchiveRecord(context.Background(), "DEMO", "note.md"); err != nil {
		t.Fatalf("ArchiveRecord: %v", err)
	}
	if rec.method != http.MethodPost || rec.path != "/v1/projects/DEMO/records/note.md/archive" {
		t.Errorf("ArchiveRecord: %s %s", rec.method, rec.path)
	}

	rec.reply = `{"id":10,"project":"DEMO","name":"note.md","archived":false}`
	if _, err := rec.client().UnarchiveRecord(context.Background(), "DEMO", "note.md"); err != nil {
		t.Fatalf("UnarchiveRecord: %v", err)
	}
	if rec.method != http.MethodDelete || rec.path != "/v1/projects/DEMO/records/note.md/archive" {
		t.Errorf("UnarchiveRecord: %s %s", rec.method, rec.path)
	}
}

func TestCreateEdgeRequest(t *testing.T) {
	rec := newRecorder(t)
	rec.status = http.StatusCreated
	rec.reply = `{"id":42,"kind":"supersedes","status":"confirmed"}`

	body := map[string]any{
		"source_type": "spec",
		"source_key":  "DEMO/auth",
		"kind":        "supersedes",
		"target_type": "record",
		"target_key":  "DEMO/2026-10-01-1000-decision-auth.md",
		"evidence":    "superseded by spec",
	}
	resp, err := rec.client().CreateEdge(context.Background(), body)
	if err != nil {
		t.Fatalf("CreateEdge: %v", err)
	}
	if resp.Status != http.StatusCreated || rec.method != http.MethodPost || rec.path != "/v1/edges" {
		t.Fatalf("CreateEdge: status=%d %s %s", resp.Status, rec.method, rec.path)
	}
	var sent map[string]any
	if err := json.Unmarshal(rec.body, &sent); err != nil {
		t.Fatalf("unmarshal sent body: %v", err)
	}
	if sent["source_type"] != "spec" || sent["source_key"] != "DEMO/auth" || sent["kind"] != "supersedes" || sent["target_key"] != "DEMO/2026-10-01-1000-decision-auth.md" {
		t.Errorf("sent body = %v", sent)
	}
}

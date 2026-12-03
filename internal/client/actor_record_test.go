package client

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWithSessionClonesClientWithoutMutatingOriginal(t *testing.T) {
	rec := newRecorder(t)
	orig := rec.client()
	orig.SessionID = "default-session"

	derived := orig.WithSession("override-session")
	if orig.SessionID != "default-session" {
		t.Fatalf("original SessionID mutated to %q", orig.SessionID)
	}
	if derived.SessionID != "override-session" {
		t.Fatalf("derived SessionID = %q, want override-session", derived.SessionID)
	}

	if _, err := derived.ListActors(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := rec.header.Get("X-Session-Id"); got != "override-session" {
		t.Errorf("X-Session-Id = %q, want override-session", got)
	}

	if _, err := orig.ListActors(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := rec.header.Get("X-Session-Id"); got != "default-session" {
		t.Errorf("original X-Session-Id = %q, want default-session", got)
	}
}

func TestActorRegistryMethods(t *testing.T) {
	rec := newRecorder(t)
	c := rec.client()
	ctx := context.Background()

	t.Run("ListActors default", func(t *testing.T) {
		if _, err := c.ListActors(ctx, false); err != nil {
			t.Fatal(err)
		}
		if rec.method != "GET" || rec.path != "/v1/actors" || rec.query.Encode() != "" {
			t.Errorf("request = %s %s?%s", rec.method, rec.path, rec.query.Encode())
		}
	})

	t.Run("ListActors includeInactive", func(t *testing.T) {
		if _, err := c.ListActors(ctx, true); err != nil {
			t.Fatal(err)
		}
		if rec.method != "GET" || rec.path != "/v1/actors" || rec.query.Encode() != "include_inactive=true" {
			t.Errorf("request = %s %s?%s", rec.method, rec.path, rec.query.Encode())
		}
	})

	t.Run("CreateActor", func(t *testing.T) {
		if _, err := c.CreateActor(ctx, "helper", "agent"); err != nil {
			t.Fatal(err)
		}
		if rec.method != "POST" || rec.path != "/v1/actors" {
			t.Errorf("request = %s %s", rec.method, rec.path)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.body, &body); err != nil {
			t.Fatal(err)
		}
		if body["id"] != "helper" || body["kind"] != "agent" {
			t.Errorf("body = %v", body)
		}
	})

	t.Run("SetActorActive disable and enable", func(t *testing.T) {
		for _, active := range []bool{false, true} {
			if _, err := c.SetActorActive(ctx, "helper", active); err != nil {
				t.Fatal(err)
			}
			if rec.method != "PATCH" || rec.path != "/v1/actors/helper" {
				t.Errorf("request = %s %s", rec.method, rec.path)
			}
			var body map[string]any
			if err := json.Unmarshal(rec.body, &body); err != nil {
				t.Fatal(err)
			}
			if body["active"] != active {
				t.Errorf("body = %v, want active=%v", body, active)
			}
		}
	})
}

func TestRecordAndSpecListGetMethods(t *testing.T) {
	rec := newRecorder(t)
	c := rec.client()
	ctx := context.Background()

	t.Run("ListRecords with filters", func(t *testing.T) {
		f := RecordFilter{
			Kind:            "decision,finding",
			Session:         "claude/sess-1",
			IncludeArchived: true,
			Page:            Page{Limit: 10, Offset: 20},
		}
		if _, err := c.ListRecords(ctx, "DEMO", f); err != nil {
			t.Fatal(err)
		}
		want := "include_archived=true&kind=decision%2Cfinding&limit=10&offset=20&session=claude%2Fsess-1"
		if rec.method != "GET" || rec.path != "/v1/projects/DEMO/records" || rec.query.Encode() != want {
			t.Errorf("request = %s %s?%s, want GET /v1/projects/DEMO/records?%s", rec.method, rec.path, rec.query.Encode(), want)
		}
	})

	t.Run("ListRecords empty filter", func(t *testing.T) {
		if _, err := c.ListRecords(ctx, "DEMO", RecordFilter{}); err != nil {
			t.Fatal(err)
		}
		if rec.method != "GET" || rec.path != "/v1/projects/DEMO/records" || rec.query.Encode() != "" {
			t.Errorf("request = %s %s?%s", rec.method, rec.path, rec.query.Encode())
		}
	})

	t.Run("GetRecord", func(t *testing.T) {
		if _, err := c.GetRecord(ctx, "DEMO", "2026-12-01-1200-decision-cache.md"); err != nil {
			t.Fatal(err)
		}
		if rec.method != "GET" || rec.path != "/v1/projects/DEMO/records/2026-12-01-1200-decision-cache.md" {
			t.Errorf("request = %s %s", rec.method, rec.path)
		}
	})

	t.Run("ListSpecs with filters", func(t *testing.T) {
		f := SpecFilter{
			Kind:            "api",
			IncludeArchived: true,
			Page:            Page{Limit: 15, Offset: 5},
		}
		if _, err := c.ListSpecs(ctx, "DEMO", f); err != nil {
			t.Fatal(err)
		}
		want := "include_archived=true&kind=api&limit=15&offset=5"
		if rec.method != "GET" || rec.path != "/v1/projects/DEMO/specs" || rec.query.Encode() != want {
			t.Errorf("request = %s %s?%s, want GET /v1/projects/DEMO/specs?%s", rec.method, rec.path, rec.query.Encode(), want)
		}
	})
}

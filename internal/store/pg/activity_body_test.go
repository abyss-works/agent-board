package pg

import (
	"context"
	"testing"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestActivityBodyPreservesOriginalText(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "BODY", Name: "Activity bodies"}); err != nil {
		t.Fatal(err)
	}
	issue, err := st.CreateIssue(ctx, trOwner, "BODY", CreateIssueInput{Title: "Activity body round trip"})
	if err != nil {
		t.Fatal(err)
	}

	wantBodies := make(map[int64]string)
	for _, tc := range []struct {
		body, projection string
	}{
		{"앞\x00뒤", "앞 뒤"},
		{"일반 댓글", "일반 댓글"},
	} {
		res, err := st.AddComment(ctx, trOwner, issue.Issue.Key, AddCommentInput{Body: tc.body})
		if err != nil {
			t.Fatalf("AddComment(%q): %v", tc.body, err)
		}
		if res.Activity.Body == nil || *res.Activity.Body != tc.body {
			t.Fatalf("AddComment(%q) did not return the original body", tc.body)
		}
		wantBodies[res.Activity.ID] = tc.body

		var projection, checksum string
		var raw []byte
		err = st.Pool().QueryRow(ctx, `SELECT a.body, a.body_raw, j.source_sha256
			FROM activity a JOIN ingest_job j ON j.id = $2 WHERE a.id = $1`,
			res.Activity.ID, res.IngestJobID,
		).Scan(&projection, &raw, &checksum)
		if err != nil {
			t.Fatal(err)
		}
		if projection != tc.projection || checksum != sha256Hex(tc.body) {
			t.Errorf("projection = %q, checksum = %q for %q", projection, checksum, tc.body)
		}
		if tc.body == tc.projection && raw != nil || tc.body != tc.projection && string(raw) != tc.body {
			t.Errorf("body_raw = %q for %q", raw, tc.body)
		}
	}

	var emptyID int64
	err = st.Pool().QueryRow(ctx, `INSERT INTO activity (issue_id, kind, actor_id, session_id, client_host, body)
		SELECT id, 'commented', $2, $3, $4, '' FROM issue WHERE key = $1 RETURNING id`,
		issue.Issue.Key, trOwner.Actor, trOwner.SessionID, trOwner.ClientHost,
	).Scan(&emptyID)
	if err != nil {
		t.Fatal(err)
	}
	wantBodies[emptyID] = ""

	check := func(t *testing.T, activities []model.Activity, total int, err error) {
		t.Helper()
		if err != nil || total != len(wantBodies)+1 || len(activities) != total {
			t.Fatalf("list got %d activities, total %d, err %v", len(activities), total, err)
		}
		for _, activity := range activities {
			if activity.Kind == model.ActivityCreated {
				if activity.Body != nil {
					t.Error("created activity should have a null body")
				}
				continue
			}
			want, ok := wantBodies[activity.ID]
			if activity.Body == nil || !ok || *activity.Body != want {
				t.Errorf("activity %d body did not match %q", activity.ID, want)
			}
		}
	}
	t.Run("issue activity", func(t *testing.T) {
		activities, total, err := st.ListIssueActivities(ctx, issue.Issue.Key, 50, 0)
		check(t, activities, total, err)
	})
	t.Run("compat activity", func(t *testing.T) {
		activities, total, err := st.CompatListActivity(ctx, CompatActivityFilter{Issues: []string{issue.Issue.Key}})
		check(t, activities, total, err)
	})
}

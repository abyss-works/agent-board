package pg

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestConcurrentTokenReplacementLeavesOneActiveToken(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const replacements = 8
	type result struct {
		revokedIDs []int64
		err        error
	}
	start := make(chan struct{})
	results := make(chan result, replacements)
	for i := range replacements {
		go func() {
			<-start
			_, revokedIDs, err := st.CreateTokenReplacing(ctx, trOwner, CreateTokenInput{
				Actor:           trWorker.Actor,
				ClientHost:      trWorker.ClientHost,
				Secret:          fmt.Sprintf("test-token-%d", i),
				ApprovedSession: trOwner.SessionID,
				ApprovedHost:    trOwner.ClientHost,
			})
			results <- result{revokedIDs: revokedIDs, err: err}
		}()
	}
	close(start)
	revokedIDs := make(map[int64]bool)
	for range replacements {
		res := <-results
		if res.err != nil {
			t.Errorf("replace token: %v", res.err)
			continue
		}
		for _, id := range res.revokedIDs {
			if revokedIDs[id] {
				t.Errorf("token ID %d reported replaced more than once", id)
			}
			revokedIDs[id] = true
		}
	}

	active, err := st.ListTokens(ctx, model.TokensActive)
	if err != nil {
		t.Fatalf("list active tokens: %v", err)
	}
	if len(active) != 1 {
		t.Errorf("active tokens = %d, want 1", len(active))
	}
	revoked, err := st.ListTokens(ctx, model.TokensRevoked)
	if err != nil {
		t.Fatalf("list revoked tokens: %v", err)
	}
	if len(revoked) != replacements-1 || len(revokedIDs) != replacements-1 {
		t.Errorf("revoked tokens = %d, reported replacements = %d, want %d each", len(revoked), len(revokedIDs), replacements-1)
	}
	for _, token := range revoked {
		if !revokedIDs[token.ID] {
			t.Errorf("revoked token ID %d was not reported as replaced", token.ID)
		}
		if token.RevokedBy == nil || *token.RevokedBy != trOwner.Actor ||
			token.RevokedSession == nil || *token.RevokedSession != trOwner.SessionID ||
			token.RevokedHost == nil || *token.RevokedHost != trOwner.ClientHost {
			t.Errorf("revocation metadata does not match the approver for token ID %d", token.ID)
		}
	}
}

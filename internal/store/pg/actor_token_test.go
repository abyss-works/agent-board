package pg

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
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

func TestEnsureActorsDoesNotReenableInactiveActor(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	deactivated, err := st.SetActorActive(ctx, "worker", false, "owner")
	if err != nil {
		t.Fatalf("SetActorActive(worker, false): %v", err)
	}
	if deactivated.Active || deactivated.UpdatedBy == nil || *deactivated.UpdatedBy != "owner" || deactivated.UpdatedAt == nil {
		t.Fatalf("deactivated = %+v, want active=false updated_by=owner", deactivated)
	}

	// Simulate server restart calling EnsureActors with the deactivated actor (and even a different kind) plus a new actor.
	if err := st.EnsureActors(ctx, []model.Actor{
		{ID: "owner", Kind: model.ActorUser},
		{ID: "worker", Kind: model.ActorUser},
		{ID: "newagent", Kind: model.ActorAgent},
	}); err != nil {
		t.Fatalf("EnsureActors after deactivation: %v", err)
	}

	gotWorker, err := st.GetActor(ctx, "worker")
	if err != nil {
		t.Fatalf("GetActor(worker): %v", err)
	}
	if gotWorker.Active || gotWorker.Kind != model.ActorAgent {
		t.Fatalf("worker after EnsureActors = %+v, want active=false kind=agent", gotWorker)
	}

	gotNew, err := st.GetActor(ctx, "newagent")
	if err != nil {
		t.Fatalf("GetActor(newagent): %v", err)
	}
	if !gotNew.Active || gotNew.Kind != model.ActorAgent {
		t.Fatalf("newagent after EnsureActors = %+v, want active=true kind=agent", gotNew)
	}
}

func TestCreateActorSetActorActiveAndListFiltered(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	// Create user and agent actors.
	alice, err := st.CreateActor(ctx, "alice", model.ActorUser, "owner")
	if err != nil {
		t.Fatalf("CreateActor(alice): %v", err)
	}
	if alice.ID != "alice" || alice.Kind != model.ActorUser || !alice.Active || alice.UpdatedBy == nil || *alice.UpdatedBy != "owner" || alice.UpdatedAt == nil {
		t.Fatalf("alice = %+v", alice)
	}

	bot, err := st.CreateActor(ctx, "bot1", model.ActorAgent, "owner")
	if err != nil {
		t.Fatalf("CreateActor(bot1): %v", err)
	}
	if bot.ID != "bot1" || bot.Kind != model.ActorAgent || !bot.Active {
		t.Fatalf("bot1 = %+v", bot)
	}

	// Duplicate IDs return ErrDuplicateKey.
	if _, err := st.CreateActor(ctx, "bot1", model.ActorAgent, "owner"); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("duplicate CreateActor(bot1) err = %v, want ErrDuplicateKey", err)
	}
	if _, err := st.CreateActor(ctx, "claude", model.ActorAgent, "owner"); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("duplicate CreateActor(claude) err = %v, want ErrDuplicateKey", err)
	}

	// Invalid ID or kind returns *model.ValidationError.
	for _, badID := range []string{"", "Bad_Actor", "with-dash"} {
		_, err := st.CreateActor(ctx, badID, model.ActorAgent, "owner")
		var ve *model.ValidationError
		if !errors.As(err, &ve) || len(ve.Fields) != 1 || ve.Fields[0].Field != "id" {
			t.Errorf("CreateActor(%q) err = %v, want *model.ValidationError on id", badID, err)
		}
	}
	{
		_, err := st.CreateActor(ctx, "validid", model.ActorKind("robot"), "owner")
		var ve *model.ValidationError
		if !errors.As(err, &ve) || len(ve.Fields) != 1 || ve.Fields[0].Field != "kind" {
			t.Errorf("CreateActor invalid kind err = %v, want *model.ValidationError on kind", err)
		}
	}

	// Toggle active off, check filtered vs unfiltered listing, then toggle back on.
	off, err := st.SetActorActive(ctx, "bot1", false, "alice")
	if err != nil {
		t.Fatalf("SetActorActive(bot1, false): %v", err)
	}
	if off.Active || off.UpdatedBy == nil || *off.UpdatedBy != "alice" {
		t.Fatalf("bot1 off = %+v", off)
	}

	activeOnly, err := st.ListActorsFiltered(ctx, false)
	if err != nil {
		t.Fatalf("ListActorsFiltered(false): %v", err)
	}
	for _, a := range activeOnly {
		if a.ID == "bot1" {
			t.Errorf("inactive actor bot1 returned by ListActorsFiltered(false)")
		}
		if !a.Active {
			t.Errorf("ListActorsFiltered(false) returned inactive actor %+v", a)
		}
	}

	allActors, err := st.ListActors(ctx)
	if err != nil {
		t.Fatalf("ListActors: %v", err)
	}
	foundBot := false
	for _, a := range allActors {
		if a.ID == "bot1" {
			foundBot = true
			if a.Active {
				t.Errorf("ListActors returned bot1 with active=true, want false")
			}
		}
	}
	if !foundBot {
		t.Errorf("ListActors missing inactive actor bot1")
	}

	on, err := st.SetActorActive(ctx, "bot1", true, "owner")
	if err != nil {
		t.Fatalf("SetActorActive(bot1, true): %v", err)
	}
	if !on.Active || on.UpdatedBy == nil || *on.UpdatedBy != "owner" {
		t.Fatalf("bot1 on = %+v", on)
	}

	// Missing actor returns ErrNotFound.
	if _, err := st.SetActorActive(ctx, "ghost", false, "owner"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetActorActive(ghost) err = %v, want ErrNotFound", err)
	}
	if _, err := st.GetActor(ctx, "ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetActor(ghost) err = %v, want ErrNotFound", err)
	}
}

func TestEnsureActorIfAbsentAndIssueDirectToken(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	// Existing user actor is never overwritten when requested as agent.
	owner, err := st.EnsureActorIfAbsent(ctx, "owner", model.ActorAgent)
	if err != nil {
		t.Fatalf("EnsureActorIfAbsent(owner, agent): %v", err)
	}
	if owner.ID != "owner" || owner.Kind != model.ActorUser || !owner.Active {
		t.Fatalf("owner = %+v, want user active", owner)
	}

	// Absent actor is created with the requested kind.
	bot, err := st.EnsureActorIfAbsent(ctx, "directbot", model.ActorAgent)
	if err != nil {
		t.Fatalf("EnsureActorIfAbsent(directbot, agent): %v", err)
	}
	if bot.ID != "directbot" || bot.Kind != model.ActorAgent || !bot.Active {
		t.Fatalf("directbot = %+v, want agent active", bot)
	}

	// Direct token issuance generates agb_<48hex> and round-trips through AuthenticateToken.
	issued, err := st.IssueDirectToken(ctx, "freshbot", "workstation", "owner")
	if err != nil {
		t.Fatalf("IssueDirectToken: %v", err)
	}
	if issued.ID < 1 || issued.Actor != "freshbot" || issued.ClientHost != "workstation" || issued.CreatedBy != "owner" {
		t.Fatalf("issued = %+v", issued)
	}
	hexPart := strings.TrimPrefix(issued.Secret, model.TokenPrefix)
	if !strings.HasPrefix(issued.Secret, model.TokenPrefix) || len(hexPart) != 48 {
		t.Fatalf("secret %q does not match agb_<48hex>", issued.Secret)
	}
	if _, err := hex.DecodeString(hexPart); err != nil {
		t.Fatalf("secret hex part invalid: %v", err)
	}
	authTok, err := st.AuthenticateToken(ctx, issued.Secret)
	if err != nil {
		t.Fatalf("AuthenticateToken: %v", err)
	}
	if authTok.ID != issued.ID || authTok.Actor != "freshbot" {
		t.Fatalf("authTok = %+v, want ID=%d Actor=freshbot", authTok, issued.ID)
	}
}

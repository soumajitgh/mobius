package session_test

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"testing"
)

type changingProfile struct{ duringLookup func() }

func (p *changingProfile) ResolveProfile(ctx context.Context, owner uuid.UUID, id string) (llm.ResolvedProfile, error) {
	if fn := p.duringLookup; fn != nil {
		p.duringLookup = nil
		fn()
	}
	return (profiles{}).ResolveProfile(ctx, owner, id)
}

func TestSendRechecksApprovalAfterLookup(t *testing.T) {
	resolver := new(changingProfile)
	m, s := readyHostSession(t, &hostRuntime{turn: endTurn}, func(o *session.Options) { o.Profiles = resolver })
	ctx := t.Context()
	resolver.duringLookup = func() {
		if err := m.SetApproval(ctx, s.ID, session.ApprovalAsk); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Send(ctx, s.ID, "stale"); !errors.Is(err, session.ErrBusy) {
		t.Fatalf("message accepted with stale approval: %v", err)
	}
	for _, e := range idle(t, m, s.ID).Events {
		if e.Type == session.EventUserMessage {
			t.Fatal("rejected message persisted")
		}
	}
}

func TestPatchRollsBackOnTranscriptFailure(t *testing.T) {
	m, db, pid := setupWith(t, &hostRuntime{turn: endTurn})
	s := settled(t, m, create(t, m, pid).ID)
	if err := db.Exec("CREATE TRIGGER fail_change BEFORE INSERT ON session_events WHEN NEW.type='approval_changed' BEGIN SELECT RAISE(ABORT,'event failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	title, profile, star, approval := "Changed", "other", true, session.ApprovalAsk
	patch := session.Patch{Title: &title, ProfileID: &profile, Starred: &star, Approval: &approval}
	ctx := t.Context()
	if err := m.Patch(ctx, s.ID, patch); err == nil {
		t.Fatal("expected failure")
	}
	got, err := m.Get(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != s.Title || got.ProfileID != s.ProfileID || got.Approval != s.Approval || got.Starred() {
		t.Fatalf("partial patch %+v", got)
	}
	if len(idle(t, m, s.ID).Events) != 0 {
		t.Fatal("partial event log")
	}
	if err := db.Exec("DROP TRIGGER fail_change").Error; err != nil {
		t.Fatal(err)
	}
	if err := m.Patch(ctx, s.ID, patch); err != nil {
		t.Fatal(err)
	}
	if len(idle(t, m, s.ID).Events) != 2 {
		t.Fatal("missing profile or approval event")
	}
}

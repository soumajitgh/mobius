package session_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

func TestSessionIndexAndActivity(t *testing.T) {
	ctx := t.Context()
	m, s := readyHostSession(t, &hostRuntime{turn: endTurn})
	owner := s.OwnerID
	rows, err := m.Index(ctx, owner, s.ProjectID)
	if err != nil || len(rows) != 1 || rows[0].ID != s.ID {
		t.Fatalf("index %v %v", rows, err)
	}
	page, err := m.PageDetails(ctx, owner, []string{s.ID})
	if err != nil || page[s.ID].ID != s.ID {
		t.Fatalf("page %v", err)
	}
	activity, err := m.ProjectActivity(ctx, owner, "")
	if err != nil || activity[s.ProjectID].Count != 1 || !activity[s.ProjectID].Last.Equal(page[s.ID].UpdatedAt) {
		t.Fatalf("activity %v %v", activity, err)
	}
	if page, err := m.PageDetails(ctx, uuid.New(), []string{s.ID}); err != nil || len(page) != 0 {
		t.Fatalf("cross-account read %v", err)
	}
}

func TestPreferencesRollback(t *testing.T) {
	ctx := t.Context()
	m, db, pid := setupWith(t, &hostRuntime{turn: endTurn})
	owner := settled(t, m, create(t, m, pid).ID).OwnerID
	if err := db.Table("users").Create(map[string]any{"id": owner.String(), "name": "Test", "email": "test@example.com", "password_hash": "unused", "role": "user"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := m.SavePreferences(ctx, owner, "claude", "", "paused"); err != nil {
		t.Fatal(err)
	}
	if err := m.SavePreferences(ctx, owner, "codex", "", "invalid"); !errors.Is(err, session.ErrInvalid) {
		t.Fatal(err)
	}
	if got, err := m.DefaultHarness(ctx, owner); err != nil || got != "claude" {
		t.Fatalf("partial harness update: %q %v", got, err)
	}
	if got, err := m.QueueStatus(ctx, owner); err != nil || got.Mode != "paused" {
		t.Fatalf("partial mode update: %+v %v", got, err)
	}
}

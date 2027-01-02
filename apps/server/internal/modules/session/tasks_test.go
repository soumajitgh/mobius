package session_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

func TestTaskQueue(t *testing.T) {
	ctx := t.Context()
	rt := &hostRuntime{turn: askTurn}
	host := &session.TaskHost{Cores: 8, SandboxCPUs: 2, SandboxBytes: 4 << 30, Latest: func() monitoring.Snapshot {
		return monitoring.Snapshot{At: time.Now().Add(-time.Millisecond), Host: &monitoring.Host{MemTotal: 16 << 30, MemUsed: 3 << 30}}
	}}
	m, db, pid := setupWith(t, rt, func(o *session.Options) { o.TaskHost = host })
	s := settled(t, m, create(t, m, pid).ID)
	owner := s.OwnerID
	if err := db.WithContext(ctx).Table("users").Create(map[string]any{
		"id":            owner.String(),
		"name":          "Test",
		"email":         "task@example.com",
		"password_hash": "unused",
		"role":          "user",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := m.SetTaskMode(ctx, owner, "paused"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.EnqueueTask(ctx, uuid.New(), s.ID, "private", "request-0"); !errors.Is(err, session.ErrNotFound) {
		t.Fatal(err)
	}
	for _, key := range []string{"request-1", "request-1", "request-2", "request-3"} {
		if _, err := m.EnqueueTask(ctx, owner, s.ID, key, key); err != nil {
			t.Fatal(err)
		}
	}
	page, next, err := m.TaskPage(ctx, owner, s.ID, "queued", 0, 2)
	if err != nil || len(page) != 2 || next == 0 || page[0].Prompt != "request-3" {
		t.Fatalf("page %v %v", page, err)
	}
	tail, end, err := m.TaskPage(ctx, owner, s.ID, "queued", next, 2)
	if err != nil || end != 0 || len(tail) != 1 || tail[0].Prompt != "request-1" {
		t.Fatalf("tail %v %v", tail, err)
	}
	if _, err := m.GetTask(ctx, uuid.New(), page[0].ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatal("task visible to another account")
	}
	board := func() session.TaskBoard {
		b, err := m.TaskBoard(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := board()
	if len(b.Tasks) != 3 || b.Hold != "Queue paused" || b.Tasks[0].Prompt != "request-1" {
		t.Fatalf("board %+v", b)
	}
	if err := m.CancelTask(ctx, uuid.New(), b.Tasks[0].ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatal(err)
	}
	if err := m.CancelTask(ctx, owner, b.Tasks[2].ID); err != nil {
		t.Fatal(err)
	}
	if err := m.SetTaskMode(ctx, owner, "auto"); err != nil {
		t.Fatal(err)
	}
	wait := func(key, status string) session.Task {
		t.Helper()
		until := time.Now().Add(7 * time.Second)
		for time.Now().Before(until) {
			for _, item := range board().Tasks {
				if item.Prompt == key && item.Status == status {
					return item
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("waiting for %s %s, %+v", key, status, board())
		return session.Task{}
	}
	first := wait("request-1", "approval")
	if board().Tasks[1].Status != "queued" {
		t.Fatal("second task bypassed busy session")
	}
	req := pendingRequest(t, m, s.ID)
	if err := m.ReplyPermission(ctx, s.ID, req.ItemID, "allow"); err != nil {
		t.Fatal(err)
	}
	wait("request-1", "done")
	second := wait("request-2", "approval")
	if err := m.CancelTask(ctx, owner, first.ID); err != nil {
		t.Fatal(err)
	}
	if !m.Running(s.ID) {
		t.Fatal("stale cancellation stopped another turn")
	}
	if err := m.CancelTask(ctx, owner, second.ID); err != nil {
		t.Fatal(err)
	}
	wait("request-2", "cancelled")
	wait("request-3", "cancelled")
}

func TestTaskRestartDoesNotReplayInterruptedWork(t *testing.T) {
	ctx := t.Context()
	rt := &hostRuntime{turn: endTurn}
	m, db, pid := setupWith(t, rt)
	s := settled(t, m, create(t, m, pid).ID)
	if err := db.WithContext(ctx).Table("users").Create(map[string]any{
		"id":            s.OwnerID.String(),
		"name":          "Test",
		"email":         "task@example.com",
		"password_hash": "unused",
		"role":          "user",
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"running-1", "pending-2"} {
		if _, err := m.EnqueueTask(ctx, s.OwnerID, s.ID, key, key); err != nil {
			t.Fatal(err)
		}
	}
	m.Close()
	if err := db.WithContext(ctx).Table("agent_tasks").Where("request_id = ?", "running-1").Update("status", "running").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Table("session_events").Create(map[string]any{
		"session_id": s.ID,
		"seq":        1,
		"type":       "turn_started",
		"created_at": time.Now().UTC().Format(time.RFC3339Nano),
	}).Error; err != nil {
		t.Fatal(err)
	}
	next, err := session.New(ctx, db, session.Options{Runtime: rt, Profiles: profiles{}})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	board, err := next.TaskBoard(ctx, s.OwnerID)
	if err != nil || len(board.Tasks) != 2 || board.Tasks[0].Prompt != "pending-2" || board.Tasks[0].Status != "queued" || board.Tasks[1].Status != "failed" {
		t.Fatalf("recovered %+v, %v", board, err)
	}
}

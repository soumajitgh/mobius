package session_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
)

func TestTaskQueue(t *testing.T) {
	ctx := t.Context()
	rt := &hostRuntime{turn: askTurn}
	host := &session.TaskHost{Cores: 8, SandboxCPUs: 2, SandboxBytes: 4 << 30, Latest: func() metrics.Snapshot {
		return metrics.Snapshot{At: time.Now().Add(-time.Millisecond), Host: &metrics.Host{MemTotal: 16 << 30, MemUsed: 3 << 30}}
	}}
	m, db, pid := setupWith(t, rt, func(o *session.Options) { o.TaskHost = host })
	s := settled(t, m, create(t, m, pid).ID)
	owner := s.OwnerID
	if _, err := db.ExecContext(ctx, `INSERT INTO users(id,name,email,password_hash,role) VALUES(?,'Test','task@example.com','unused','user')`, owner.String()); err != nil {
		t.Fatal(err)
	}
	if err := m.SetTaskMode(ctx, owner, "paused"); err != nil {
		t.Fatal(err)
	}
	if err := m.EnqueueTask(ctx, uuid.New(), s.ID, "private", "request-0"); !errors.Is(err, session.ErrNotFound) {
		t.Fatal(err)
	}
	for _, key := range []string{"request-1", "request-1", "request-2", "request-3"} {
		if err := m.EnqueueTask(ctx, owner, s.ID, key, key); err != nil {
			t.Fatal(err)
		}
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
	if _, err := db.ExecContext(ctx, `INSERT INTO users(id,name,email,password_hash,role) VALUES(?,'Test','task@example.com','unused','user')`, s.OwnerID.String()); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"running-1", "pending-2"} {
		if err := m.EnqueueTask(ctx, s.OwnerID, s.ID, key, key); err != nil {
			t.Fatal(err)
		}
	}
	m.Close()
	if _, err := db.ExecContext(ctx, "UPDATE agent_tasks SET status='running' WHERE request_id='running-1'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO session_events(session_id,seq,type,created_at) VALUES(?,1,'turn_started',?)`, s.ID, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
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

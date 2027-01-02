package task_test

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/task"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"go.uber.org/zap"
)

func TestPruneTerminalTasks(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "mobius.db")
	if err := database.PrepareSQLite(path); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Pool.Close() })
	prov, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.Up(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	old := database.FormatTimestamp(now.Add(-45 * 24 * time.Hour))
	recent := database.FormatTimestamp(now.Add(-time.Hour))
	owner := uuid.New().String()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO users(id,name,email,password_hash,role) VALUES(?,'Owner','owner@example.com','unused','admin')", []any{owner}},
		{"INSERT INTO projects(id,name,created_at,updated_at) VALUES('proj1','Demo',?,?)", []any{old, old}},
		{"INSERT INTO project_sessions(id,project_id,owner_id,profile_id,title,status,created_at,updated_at) VALUES('sess1','proj1',?,'prof','Session','ready',?,?)", []any{owner, old, old}},
		{"INSERT INTO agent_tasks(id,owner_id,request_id,session_id,prompt,status,created_at,updated_at) VALUES('t-old-done',?,'r1','sess1','p','done',?,?)", []any{owner, old, old}},
		{"INSERT INTO agent_tasks(id,owner_id,request_id,session_id,prompt,status,created_at,updated_at) VALUES('t-old-fail',?,'r2','sess1','p','failed',?,?)", []any{owner, old, old}},
		{"INSERT INTO agent_tasks(id,owner_id,request_id,session_id,prompt,status,created_at,updated_at) VALUES('t-old-queued',?,'r3','sess1','p','queued',?,?)", []any{owner, old, old}},
		{"INSERT INTO agent_tasks(id,owner_id,request_id,session_id,prompt,status,created_at,updated_at) VALUES('t-new-done',?,'r4','sess1','p','done',?,?)", []any{owner, recent, recent}},
	} {
		if err := db.DB.Exec(stmt.sql, stmt.args...).Error; err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	svc, err := task.New(ctx, db.DB, &mu, nil, nil, zap.NewNop().Sugar())
	if err != nil {
		t.Fatal(err)
	}
	pruned, err := svc.Prune(ctx, now.Add(-30*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if pruned != 2 {
		t.Fatalf("pruned = %d, want 2", pruned)
	}
	var ids []string
	if err := db.DB.Table("agent_tasks").Order("id").Pluck("id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != "t-new-done" || ids[1] != "t-old-queued" {
		t.Fatalf("remaining tasks = %v, want [t-new-done t-old-queued]", ids)
	}
}

package sandbox_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
	"github.com/soumajitgh/mobius/server/migrations"
)

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	check(t, database.PrepareSQLite(path))
	db, err := database.OpenSQLite(t.Context(), path)
	check(t, err)
	t.Cleanup(func() { _ = db.Pool.Close() })
	return db.Pool
}

func managers(t *testing.T, db *sql.DB, dir string, engine *docker.Backend) (project.Manager, *sandbox.Lifecycle, project.Workspace) {
	t.Helper()
	projects, err := project.New(t.Context(), db, dir)
	check(t, err)
	workspace, err := project.NewWorkspace(dir)
	check(t, err)
	sandboxes, err := sandbox.New(db, workspace, engine, sandbox.DefaultLimits())
	check(t, err)
	return projects, sandboxes, workspace
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func execSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query, args...)
	check(t, err)
}

func migrate(t *testing.T, db *sql.DB) {
	t.Helper()
	migrations, err := migrations.Provider(db, nil)
	check(t, err)
	_, err = migrations.Up(t.Context())
	check(t, err)
}

func current(t *testing.T, ctx context.Context, manager sandbox.Manager, projectID string, want sandbox.SandboxStatus) *sandbox.Sandbox {
	t.Helper()
	s, err := manager.Get(ctx, projectID)
	check(t, err)
	if s.Status != want {
		t.Fatalf("sandbox = %+v, want status %s", s, want)
	}
	return s
}

func TestInitializeProjectSandbox(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "db", "mobius.db")
	db := openDB(t, path)
	migrate(t, db)
	projects, first, _ := managers(t, db, filepath.Join(dir, "projects"), nil)
	_, second, _ := managers(t, openDB(t, path), filepath.Join(dir, "projects"), nil)
	ctx := t.Context()
	p, err := projects.Create(ctx, project.CreateRequest{Name: "New", SetupInstructions: "Use Go"})
	check(t, err)
	if _, err := first.Get(ctx, p.ID); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("new project has a sandbox: %v", err)
	}
	if _, err := first.Initialize(ctx, uuid.NewString()); !errors.Is(err, project.ErrNotFound) {
		t.Fatalf("initialize missing project: %v", err)
	}

	const requests = 8
	results := make(chan string, requests)
	var concurrent sync.WaitGroup
	for i := range requests {
		concurrent.Go(func() {
			manager := []*sandbox.Lifecycle{first, second}[i%2]
			s, err := manager.Initialize(ctx, p.ID)
			if err != nil {
				t.Error(err)
				return
			}
			results <- s.ID
		})
	}
	concurrent.Wait()
	close(results)
	s := current(t, ctx, first, p.ID, sandbox.Pending)
	if s.Health != sandbox.Unknown || s.ContainerID != "" || s.ImageID != "" || s.CreatedAt.IsZero() || s.UpdatedAt != s.CreatedAt {
		t.Fatalf("unexpected pending sandbox: %+v", s)
	}
	for id := range results {
		if id != s.ID {
			t.Fatalf("duplicate sandbox %q for project %q", id, p.ID)
		}
	}
	sid := uuid.NewString()
	if err := first.EnsureSessionRunning(ctx, p.ID, sid); !errors.Is(err, sandbox.ErrUnprovisioned) {
		t.Fatalf("ensure session running without image: %v", err)
	}
	if err := first.RestartSession(ctx, p.ID, sid); !errors.Is(err, sandbox.ErrUnprovisioned) {
		t.Fatalf("restart session without image: %v", err)
	}
	check(t, first.Remove(ctx, p.ID))
	check(t, first.Remove(ctx, p.ID))
	if _, err := first.Get(ctx, p.ID); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("get removed sandbox: %v", err)
	}
}

func TestMigrateProjectImagePins(t *testing.T) {
	dir := t.TempDir()
	db := openDB(t, filepath.Join(dir, "db", "mobius.db"))
	provider, err := migrations.Provider(db, nil)
	check(t, err)
	ctx := t.Context()
	_, err = provider.UpTo(ctx, 20261208000000)
	check(t, err)

	owner, group, version, latest := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	imageID := "sha256:" + strings.Repeat("a", 64)
	baseID := "sha256:" + strings.Repeat("b", 64)
	nextID := "sha256:" + strings.Repeat("c", 64)
	execSQL(t, db, "INSERT INTO users(id,name,email,password_hash) VALUES(?, 'Owner','owner@example.com','unused')", owner)
	for i, release := range []struct{ version, image string }{{version, imageID}, {latest, nextID}} {
		var parent any
		if i > 0 {
			parent = version
		}
		execSQL(t, db, `INSERT INTO environment_versions
			(id,owner_id,environment_id,version,parent_id,input,base_image,runner_checksum,source_image,suite,status,image_id,created,deadline)
			VALUES(?,?,?,?,?,'{}',?,'','','','ready',?,'','')`, release.version, owner, group, i+1, parent, baseID, release.image)
	}

	projectsDir := filepath.Join(dir, "projects")
	workspace, err := project.NewWorkspace(projectsDir)
	check(t, err)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	ids := []string{uuid.NewString(), uuid.NewString()}
	for i, id := range ids {
		var deletedAt any
		if i == 1 {
			deletedAt = now
		}
		execSQL(t, db, `INSERT INTO projects(id,name,description,repository_url,default_branch,environment_id,environment_version_id,image_id,created_at,updated_at,deleted_at)
			VALUES(?, 'Legacy','Description','git@example.com:org/repo.git','main',?,?,?,?,?,?)`, id, group, version, imageID, now, now, deletedAt)
		check(t, os.MkdirAll(workspace.RepositoryPath(id), 0o700))
		check(t, os.MkdirAll(workspace.WorktreesPath(id), 0o700))
		check(t, os.WriteFile(filepath.Join(workspace.RepositoryPath(id), "local.txt"), []byte("local changes"), 0o600))
	}
	execSQL(t, db, "INSERT INTO environment_projects(owner_id,project_id,version_id) VALUES(?,?,?)", owner, ids[0], latest)
	execSQL(t, db, "INSERT INTO environment_events(build_id,timestamp,kind,message) VALUES(?,'','state','ready')", version)

	migrate(t, db)
	projects, sandboxes, _ := managers(t, db, projectsDir, nil)
	p, err := projects.Get(ctx, ids[0])
	check(t, err)
	if p.Name != "Legacy" || p.Description != "Description" || p.RepositoryURL != "git@example.com:org/repo.git" ||
		p.DefaultBranch != "main" || p.SetupInstructions != "" || p.CreatedAt.Format(time.RFC3339Nano) != now {
		t.Fatalf("project metadata changed: %+v", p)
	}
	if _, err := projects.Get(ctx, ids[1]); !errors.Is(err, project.ErrNotFound) {
		t.Fatalf("deleted project became active: %v", err)
	}
	for _, id := range ids {
		s := current(t, ctx, sandboxes, id, sandbox.Ready)
		if s.ImageID != imageID || s.BaseImageID != baseID || s.ImageTag != fmt.Sprintf("mobius/env/%s:v1", group) ||
			s.ContainerID != "" || s.Health != sandbox.Unknown {
			t.Fatalf("wrong migrated pin: %+v", s)
		}
		contents, err := os.ReadFile(filepath.Join(workspace.RepositoryPath(id), "local.txt"))
		check(t, err)
		if string(contents) != "local changes" {
			t.Fatalf("workspace data changed: %q", contents)
		}
	}
	var count int
	check(t, db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name GLOB 'environment_*'").Scan(&count))
	if count != 0 {
		t.Fatalf("%d environment schema objects remain", count)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO sandboxes(id,project_id,status,health,created_at,updated_at)
		VALUES('duplicate',?,'pending','unknown',?,?)`, ids[0], now, now); err == nil {
		t.Fatal("sandbox ownership constraint allowed a second record")
	}
}

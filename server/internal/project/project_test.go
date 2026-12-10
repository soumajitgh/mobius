package project_test

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/migrations"
)

func openRegistry(t *testing.T, data config.DataDir) *sql.DB {
	t.Helper()
	if err := database.PrepareSQLite(data.DatabasePath()); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(t.Context(), data.DatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Pool.Close() })
	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db.Pool
}

func manager(t *testing.T, db *sql.DB, data config.DataDir) project.Manager {
	t.Helper()
	m, err := project.New(t.Context(), db, data.ProjectsPath())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func setup(t *testing.T) (config.DataDir, *sql.DB, project.Manager, project.Workspace) {
	t.Helper()
	data, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db := openRegistry(t, data)
	workspace, err := project.NewWorkspace(data.ProjectsPath())
	if err != nil {
		t.Fatal(err)
	}
	return data, db, manager(t, db, data), workspace
}

func exec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestProjectsPersistWithSetupInstructions(t *testing.T) {
	data, db, m, workspace := setup(t)
	ctx := t.Context()
	req := project.CreateRequest{
		Name: " First project ", Description: "Initial description",
		RepositoryURL: "git@example.com:org/repo.git", DefaultBranch: "release/v1", SetupInstructions: "Install Go and run tests",
	}
	first, err := m.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.SetupInstructions != req.SetupInstructions || first.Name != "First project" ||
		first.CreatedAt.IsZero() || first.CreatedAt != first.UpdatedAt {
		t.Fatalf("unexpected project: %+v", first)
	}
	exists, err := workspace.Exists(first.ID)
	if err != nil || !exists {
		t.Fatalf("workspace exists = %v, %v", exists, err)
	}
	for _, path := range []string{workspace.ProjectRoot(first.ID), workspace.WorkspacePath(first.ID), workspace.RepositoryPath(first.ID), workspace.LogsPath(first.ID)} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("workspace directory %s has mode %v", path, info.Mode())
		}
	}
	source := filepath.Join(workspace.RepositoryPath(first.ID), "uncommitted.txt")
	if err := os.WriteFile(source, []byte("local edits"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := m.Create(ctx, req)
	if err != nil || second.ID == first.ID {
		t.Fatalf("second project = %+v, %v", second, err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openRegistry(t, data)
	m = manager(t, db, data)
	persisted, err := m.Get(ctx, first.ID)
	if err != nil || *persisted != *first {
		t.Fatalf("project after restart = %+v, %v, want %+v", persisted, err, first)
	}
	name, clear, instructions := "Renamed", "", "Use the project toolchain"
	if err := m.Update(ctx, first.ID, project.UpdateRequest{Name: &name, Description: &clear, SetupInstructions: &instructions}); err != nil {
		t.Fatal(err)
	}
	updated, err := m.Get(ctx, first.ID)
	if err != nil || updated.ID != first.ID || updated.Name != name || updated.Description != "" ||
		updated.RepositoryURL != req.RepositoryURL || updated.DefaultBranch != req.DefaultBranch ||
		updated.SetupInstructions != instructions || updated.CreatedAt != first.CreatedAt || !updated.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("updated project = %+v, %v", updated, err)
	}

	if err := m.Delete(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	m = manager(t, db, data)
	if _, err := m.Get(ctx, first.ID); !errors.Is(err, project.ErrNotFound) {
		t.Fatalf("get deleted project = %v", err)
	}
	if err := m.Update(ctx, first.ID, project.UpdateRequest{Name: &name}); !errors.Is(err, project.ErrNotFound) {
		t.Fatalf("update deleted project = %v", err)
	}
	if err := m.Delete(ctx, first.ID); !errors.Is(err, project.ErrNotFound) {
		t.Fatalf("delete missing project = %v", err)
	}
	content, err := os.ReadFile(source)
	if err != nil || string(content) != "local edits" {
		t.Fatalf("source after deletion = %q, %v", content, err)
	}
	projects, err := m.List(ctx)
	if err != nil || len(projects) != 1 || projects[0].ID != second.ID {
		t.Fatalf("active projects = %+v, %v", projects, err)
	}
}

func TestValidationAndFailedCreateRollback(t *testing.T) {
	data, db, m, workspace := setup(t)
	ctx := t.Context()

	for _, tc := range []struct {
		name string
		req  project.CreateRequest
		want error
	}{
		{"blank name", project.CreateRequest{Name: " "}, project.ErrInvalid},
		{"local URL", project.CreateRequest{Name: "name", RepositoryURL: "file:///tmp/repo"}, project.ErrInvalid},
		{"remote helper", project.CreateRequest{Name: "name", RepositoryURL: "helper::repository"}, project.ErrInvalid},
		{"bad branch", project.CreateRequest{Name: "name", DefaultBranch: "release/../main"}, project.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := m.Create(t.Context(), tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("create = %v, want %v", err, tc.want)
			}
		})
	}

	exec(t, db, `CREATE TRIGGER reject_project BEFORE INSERT ON projects
		BEGIN SELECT RAISE(ABORT, 'test rejection'); END`)
	req := project.CreateRequest{Name: "name"}
	if _, err := m.Create(ctx, req); err == nil || !strings.Contains(err.Error(), "test rejection") {
		t.Fatalf("create with rejecting database = %v", err)
	}
	entries, err := os.ReadDir(data.ProjectsPath())
	if err != nil || len(entries) != 0 {
		t.Fatalf("workspaces after failure = %v, %v", entries, err)
	}
	projects, err := m.List(ctx)
	if err != nil || len(projects) != 0 {
		t.Fatalf("projects after failure = %+v, %v", projects, err)
	}
	exec(t, db, "DROP TRIGGER reject_project")

	outside := t.TempDir()
	if err := os.Rename(data.ProjectsPath(), data.ProjectsPath()+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, data.ProjectsPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, req); !errors.Is(err, project.ErrUnsafeWorkspace) {
		t.Fatalf("create with symlinked workspace root = %v", err)
	}
	entries, err = os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside directory after failure = %v, %v", entries, err)
	}
	if err := os.Remove(data.ProjectsPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(data.ProjectsPath()+"-original", data.ProjectsPath()); err != nil {
		t.Fatal(err)
	}

	p, err := m.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	updatedName, invalidBranch := "should not apply", "release/../main"
	if err := m.Update(ctx, p.ID, project.UpdateRequest{Name: &updatedName, DefaultBranch: &invalidBranch}); !errors.Is(err, project.ErrInvalid) {
		t.Fatalf("update with an invalid branch = %v", err)
	}
	got, err := m.Get(ctx, p.ID)
	if err != nil || *got != *p {
		t.Fatalf("project after failed update = %+v, %v", got, err)
	}
	for _, id := range []string{"../escape", p.ID + "/..", strings.ToUpper(p.ID), uuid.Nil.String()} {
		if workspace.ProjectRoot(id) != "" || workspace.WorkspacePath(id) != "" ||
			workspace.RepositoryPath(id) != "" || workspace.SessionsPath(id) != "" || workspace.LogsPath(id) != "" {
			t.Fatalf("derived paths for invalid ID %q", id)
		}
		if _, err := workspace.Exists(id); !errors.Is(err, project.ErrInvalid) {
			t.Fatalf("exists with invalid ID %q = %v", id, err)
		}
		if err := m.Delete(ctx, id); !errors.Is(err, project.ErrInvalid) {
			t.Fatalf("delete with invalid ID %q = %v", id, err)
		}
	}
}

func TestRecoveryPreservesRetainedDataAndSymlinks(t *testing.T) {
	data, db, m, workspace := setup(t)
	deleted, err := m.Create(t.Context(), project.CreateRequest{Name: "Empty project"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(t.Context(), deleted.ID); err != nil {
		t.Fatal(err)
	}

	partial := nanoid.New()
	if err := os.MkdirAll(workspace.RepositoryPath(partial), 0o700); err != nil {
		t.Fatal(err)
	}
	populated := nanoid.New()
	if err := os.MkdirAll(workspace.RepositoryPath(populated), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(workspace.RepositoryPath(populated), ".git")
	if err := os.WriteFile(file, []byte("gitdir: elsewhere"), 0o600); err != nil {
		t.Fatal(err)
	}
	linked := nanoid.New()
	if err := os.Mkdir(workspace.ProjectRoot(linked), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	protected := filepath.Join(outside, "repository")
	if err := os.Mkdir(protected, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, workspace.WorkspacePath(linked)); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Exists(linked); !errors.Is(err, project.ErrUnsafeWorkspace) {
		t.Fatalf("exists with symlinked workspace = %v", err)
	}
	internal := nanoid.New()
	if err := os.Mkdir(workspace.ProjectRoot(internal), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", deleted.ID, "workspace"), workspace.WorkspacePath(internal)); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Exists(internal); !errors.Is(err, project.ErrUnsafeWorkspace) {
		t.Fatalf("exists with internal symlink = %v", err)
	}

	manager(t, db, data)
	if _, err := os.Lstat(workspace.ProjectRoot(partial)); !os.IsNotExist(err) {
		t.Fatalf("partial workspace after recovery = %v", err)
	}
	for _, path := range []string{file, protected, workspace.WorkspacePath(linked), workspace.WorkspacePath(internal), workspace.RepositoryPath(deleted.ID)} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("recovery removed %s: %v", path, err)
		}
	}
}

func TestConcurrentManagers(t *testing.T) {
	data, _, first, workspace := setup(t)
	second := manager(t, openRegistry(t, data), data)
	ctx := t.Context()

	const count = 12
	ids := make(chan string, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			m := []project.Manager{first, second}[i%2]
			p, err := m.Create(ctx, project.CreateRequest{Name: fmt.Sprintf("project %d", i)})
			if err != nil {
				t.Errorf("concurrent create: %v", err)
				return
			}
			ids <- p.ID
		})
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		if seen[id] {
			t.Errorf("duplicate project ID %s", id)
		}
		seen[id] = true
		if exists, err := workspace.Exists(id); err != nil || !exists {
			t.Errorf("workspace %s exists = %v, %v", id, exists, err)
		}
	}
	all, err := first.List(ctx)
	if err != nil || len(all) != count || len(seen) != count {
		t.Fatalf("got %d registry entries and %d created IDs, error %v", len(all), len(seen), err)
	}

	id := all[0].ID
	name, description := "Concurrent name", "Concurrent description"
	wg.Go(func() {
		if err := first.Update(ctx, id, project.UpdateRequest{Name: &name}); err != nil {
			t.Errorf("update name: %v", err)
		}
	})
	wg.Go(func() {
		if err := second.Update(ctx, id, project.UpdateRequest{Description: &description}); err != nil {
			t.Errorf("update description: %v", err)
		}
	})
	wg.Wait()
	p, err := first.Get(ctx, id)
	if err != nil || p.Name != name || p.Description != description {
		t.Fatalf("concurrent updates = %+v, %v", p, err)
	}
}

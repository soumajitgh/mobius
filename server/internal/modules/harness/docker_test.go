package harness_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/platform/database"
	"github.com/soumajitgh/mobius/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/server/internal/runtime/sandbox/docker"
	"github.com/soumajitgh/mobius/server/migrations"
)

// oldBundle pretends the sandbox image bundles old harness versions, so the
// newest ones install.
type oldBundle struct{ *sandbox.Lifecycle }

func (o oldBundle) BaseHarnesses(ctx context.Context) (string, map[string]string, error) {
	arch, bundled, err := o.Lifecycle.BaseHarnesses(ctx)
	for kind := range bundled {
		bundled[kind] = "0.0.1"
	}
	return arch, bundled, err
}

// TestDockerInstall installs the newest published version of every harness from
// npm and GitHub, and starts each one, without a prompt.
func TestDockerInstall(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_DOCKER") != "1" {
		t.Skip("run make test-sandbox to test against Docker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	t.Cleanup(cancel) // The parallel subtests outlive this function.
	engine, err := docker.New(ctx)
	check(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	// Each run has its own server state.
	run := func(t *testing.T, request func(string) (protocol.StartRequest, error), kinds ...string) (*harness.Service, *sandbox.Lifecycle, string) {
		dir := t.TempDir()
		path := filepath.Join(dir, "db", "mobius.db")
		check(t, database.PrepareSQLite(path))
		db, err := database.OpenSQLite(ctx, path)
		check(t, err)
		t.Cleanup(func() { _ = db.Pool.Close() })
		provider, err := migrations.Provider(db.Pool, nil)
		check(t, err)
		_, err = provider.Up(ctx)
		check(t, err)
		projects := filepath.Join(dir, "projects")
		check(t, os.Mkdir(projects, 0o700))
		workspace, err := project.NewWorkspace(projects)
		check(t, err)
		sandboxes, err := sandbox.New(db.DB, workspace, engine, sandbox.Limits{CPUs: 2, MemoryBytes: 2 << 30, PIDs: 512}, nil)
		check(t, err)
		root := filepath.Join(dir, "harnesses")
		sandboxes.UseHarnesses(root)
		versions, err := harness.New(ctx, harness.Options{DB: db.DB, Root: root, Sandbox: oldBundle{sandboxes}, CheckRequest: request})
		check(t, err)
		running, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); versions.Run(running) }()
		t.Cleanup(func() { stop(); <-done })
		for _, kind := range kinds {
			check(t, versions.Update(kind))
		}
		for _, kind := range kinds {
			for versions.Statuses()[kind].Updating {
				if ctx.Err() != nil {
					t.Fatalf("%s did not finish installing", kind)
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		return versions, sandboxes, root
	}

	t.Run("working", func(t *testing.T) {
		t.Parallel()
		versions, sandboxes, root := run(t, session.CheckRequest, session.HarnessKinds...)
		programs := map[string][]string{"opencode": {"opencode"}, "codex": {"codex-acp", "codex"}, "claude": {"claude-acp", "claude"}}
		scratch := t.TempDir()
		check(t, sandboxes.RunHarness(ctx, scratch, func(exec harness.Exec, _ string) error {
			for kind, names := range programs {
				status := versions.Statuses()[kind]
				if status.Error != "" || status.Bundled || status.Version != status.Latest {
					t.Errorf("%s = %+v", kind, status)
					continue
				}
				t.Logf("%s %s", kind, status.Version)
				version, release := versions.Acquire(kind)
				defer release()
				for _, name := range names {
					var output strings.Builder
					code, err := exec(ctx, []string{"env", "HOME=/tmp", protocol.HarnessBinary(kind, version, name), "--version"}, nil, &output)
					if err != nil || code != 0 || output.Len() == 0 {
						t.Errorf("%s --version = %q, exit %d, %v", name, output.String(), code, err)
					}
				}
				code, err := exec(ctx, []string{"touch", filepath.Dir(protocol.HarnessBinary(kind, version, "x"))}, nil, io.Discard)
				if err != nil || code == 0 {
					t.Errorf("a container can change %s: exit %d, %v", kind, code, err)
				}
			}
			return nil
		}))
		if left, err := os.ReadDir(filepath.Join(root, ".staging")); err != nil || len(left) != 0 {
			t.Errorf("left %v, %v behind", left, err)
		}
	})
	t.Run("broken", func(t *testing.T) {
		t.Parallel()
		versions, _, root := run(t, func(kind string) (protocol.StartRequest, error) {
			request, err := session.CheckRequest(kind)
			request.Agent = "no-such-mode"
			return request, err
		}, session.HarnessOpenCode)
		status := versions.Statuses()[session.HarnessOpenCode]
		if !status.Bundled || status.Rejected == "" || !strings.Contains(status.Error, "the check failed") {
			t.Errorf("status = %+v", status)
		}
		t.Log(status.Error)
		if left, _ := os.ReadDir(filepath.Join(root, session.HarnessOpenCode)); len(left) != 0 {
			t.Errorf("kept %v", left)
		}
	})
	t.Cleanup(func() {
		found, err := engine.Find(context.WithoutCancel(ctx), map[string]string{docker.ManagedLabel: "true", "mobius.resource.type": "harness"})
		check(t, err)
		for _, c := range found {
			// Another server on this Docker host may be installing too.
			if strings.Contains(c.Workspace, t.Name()) {
				t.Errorf("install container left: %+v", c)
			}
		}
	})
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

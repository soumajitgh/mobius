package sandbox_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
)

func gitCommit(t *testing.T, repo, message string) {
	t.Helper()
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", message}} {
		args = append([]string{"-c", "safe.directory=" + repo}, args...)
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
}

func TestProvisionWithMobiusDir(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_DOCKER") != "1" {
		t.Skip("run make test-sandbox")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	engine, err := docker.New(ctx)
	check(t, err)
	defer engine.Close()

	dir := t.TempDir()
	db := openDB(t, filepath.Join(dir, "db", "mobius.db"))
	migrate(t, db)
	projects, life, ws := managers(t, db, filepath.Join(dir, "projects"), engine)
	p, err := projects.Create(ctx, project.CreateRequest{Name: "Mobius dir fixture"})
	check(t, err)
	defer life.Remove(context.Background(), p.ID)

	_, err = ws.PrepareRepository(ctx, *p, nil)
	check(t, err)
	repo := ws.RepositoryPath(p.ID)
	check(t, os.WriteFile(filepath.Join(repo, "README.md"), []byte("# demo\n"), 0o600))
	gitCommit(t, repo, "Initial commit")

	provision := sandbox.Provisioner{Lifecycle: life, Projects: projects}

	// 1. Without .mobius/Dockerfile, provisioning pins directly to mobius/base.
	s, err := provision.Provision(ctx, sandbox.ProvisionRequest{ProjectID: p.ID, Owner: uuid.New()})
	check(t, err)
	if s.ImageTag != sandbox.BaseImageTag || s.ImageID != s.BaseImageID || s.Status != sandbox.Ready || s.Health != sandbox.Healthy {
		t.Fatalf("expected mobius/base pin, got: %+v", s)
	}

	// 2. With a valid .mobius/Dockerfile, provisioning builds a custom project image.
	mobiusDir := filepath.Join(repo, ".mobius")
	check(t, os.MkdirAll(mobiusDir, 0o700))
	dockerfile := "ARG MOBIUS_BASE\nFROM ${MOBIUS_BASE}\nUSER root\nRUN printf '#!/bin/sh\\necho custom-ok\\n' > /usr/local/bin/mobius-custom-check && chmod +x /usr/local/bin/mobius-custom-check\nUSER mobius\nWORKDIR /workspace\n"
	check(t, os.WriteFile(filepath.Join(mobiusDir, "Dockerfile"), []byte(dockerfile), 0o600))
	gitCommit(t, repo, "Add .mobius/Dockerfile")

	custom, err := provision.Provision(ctx, sandbox.ProvisionRequest{ProjectID: p.ID, Owner: uuid.New()})
	check(t, err)
	defer engine.RemoveImage(context.Background(), custom.ImageTag)
	if custom.ImageTag != "mobius/project/"+p.ID+":v1" || custom.ImageID == custom.BaseImageID || custom.Status != sandbox.Ready {
		t.Fatalf("expected custom project image, got: %+v", custom)
	}

	// Run a session container on the custom image and verify the installed tool.
	sid := nanoid.New()
	check(t, ws.PrepareSessionWorkspace(ctx, p.ID, sid, protocol.Branch(sid)))
	var out bytes.Buffer
	exit, err := life.ExecSession(ctx, p.ID, sid, []string{"mobius-custom-check"}, nil, &out, io.Discard)
	check(t, err)
	if exit != 0 || strings.TrimSpace(out.String()) != "custom-ok" {
		t.Fatalf("custom tool output = %q, exit %d", out.String(), exit)
	}

	// 3. An invalid .mobius/Dockerfile (e.g. leaves USER root) is rejected while keeping the prior image.
	badDockerfile := "ARG MOBIUS_BASE\nFROM ${MOBIUS_BASE}\nUSER root\n"
	check(t, os.WriteFile(filepath.Join(mobiusDir, "Dockerfile"), []byte(badDockerfile), 0o600))
	gitCommit(t, repo, "Break .mobius/Dockerfile")

	if _, err := provision.Provision(ctx, sandbox.ProvisionRequest{ProjectID: p.ID, Owner: uuid.New()}); err == nil {
		t.Fatal("accepted .mobius/Dockerfile that leaves USER root")
	}
	previous, err := life.Get(ctx, p.ID)
	check(t, err)
	if previous.ImageID != custom.ImageID || previous.Stage != "failed" || previous.Status != sandbox.Ready {
		t.Fatalf("failed rebuild lost previous image: %+v", previous)
	}

	// 4. Model an unclean process exit after the stage claim. Recovery marks it cancelled.
	execSQL(t, db, "UPDATE sandboxes SET provision_stage='building',status='provisioning' WHERE project_id=?", p.ID)
	check(t, life.Recover(ctx))
	check(t, life.Recover(ctx))
	previous, err = life.Get(ctx, p.ID)
	check(t, err)
	if previous.Stage != "cancelled" || previous.Status != sandbox.Ready || previous.ImageID != custom.ImageID {
		t.Fatalf("unexpected recovered sandbox: %+v", previous)
	}
}

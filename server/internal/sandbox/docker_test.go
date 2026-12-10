package sandbox_test

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
)

func TestDockerLifecycle(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_DOCKER") != "1" {
		t.Skip("run make test-sandbox to test against Docker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	engine, err := docker.New(ctx)
	check(t, err)
	t.Cleanup(func() { _ = engine.Close() })
	dir := t.TempDir()
	dbPath, projectsDir := filepath.Join(dir, "db", "mobius.db"), filepath.Join(dir, "projects")
	db := openDB(t, dbPath)
	migrate(t, db)
	projects, first, workspace := managers(t, db, projectsDir, engine)
	_, second, _ := managers(t, openDB(t, dbPath), projectsDir, engine)

	p, err := projects.Create(ctx, project.CreateRequest{Name: "Docker lifecycle"})
	check(t, err)
	tag := "mobius/project/" + p.ID + ":v1"
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := engine.RemoveImage(cleanup, tag); err != nil {
			t.Errorf("remove test image: %v", err)
		}
	})
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := second.Remove(cleanup, p.ID); err != nil {
			t.Errorf("remove test sandbox: %v", err)
		}
	})
	_, err = first.Initialize(ctx, p.ID)
	check(t, err)
	base, err := engine.InspectImage(ctx, sandbox.BaseImageTag)
	check(t, err)
	labels := map[string]string{docker.ManagedLabel: "true", "mobius.project.id": p.ID, "mobius.resource.type": "image"}
	img := buildTestImage(t, ctx, engine, tag, labels)
	if img == base.ID {
		t.Fatal("project image has the base image ID")
	}
	execSQL(t, db, "UPDATE sandboxes SET base_image_id=?, image_id=?, image_tag=?, status='ready' WHERE project_id=?",
		base.ID, img, tag, p.ID)

	// Prepare two isolated session workspaces on the same project.
	sid1, sid2 := nanoid.New(), nanoid.New()
	check(t, workspace.PrepareSessionWorkspace(ctx, p.ID, sid1, protocol.Branch(sid1)))
	check(t, workspace.PrepareSessionWorkspace(ctx, p.ID, sid2, protocol.Branch(sid2)))

	var starts sync.WaitGroup
	for _, m := range []sandbox.Manager{first, second, first, second} {
		starts.Go(func() {
			if err := m.EnsureSessionRunning(ctx, p.ID, sid1); err != nil {
				t.Error(err)
			}
		})
	}
	starts.Wait()
	check(t, first.EnsureSessionRunning(ctx, p.ID, sid2))

	c1, err := first.SessionContainer(ctx, p.ID, sid1)
	check(t, err)
	c2, err := first.SessionContainer(ctx, p.ID, sid2)
	check(t, err)
	if c1.ID == "" || c2.ID == "" || c1.ID == c2.ID {
		t.Fatalf("expected two distinct session containers, got %+v and %+v", c1, c2)
	}
	if c1.Name != "mobius-session-"+sid1 || c2.Name != "mobius-session-"+sid2 {
		t.Fatalf("unexpected container names: %q, %q", c1.Name, c2.Name)
	}
	waitForRunner(t, ctx, first, p.ID, sid1)
	waitForRunner(t, ctx, first, p.ID, sid2)

	// Verify non-root execution, no Docker socket, and cross-session isolation.
	var uid bytes.Buffer
	exit, err := first.ExecSession(ctx, p.ID, sid1, []string{"id", "-u"}, nil, &uid, io.Discard)
	check(t, err)
	if exit != 0 || strings.TrimSpace(uid.String()) == "0" || uid.Len() == 0 {
		t.Fatalf("runtime did not run as non-root: uid=%q exit=%d", uid.String(), exit)
	}
	exit, err = first.ExecSession(ctx, p.ID, sid1, []string{"test", "!", "-S", "/var/run/docker.sock"}, nil, io.Discard, io.Discard)
	check(t, err)
	if exit != 0 {
		t.Fatalf("Docker socket is accessible, exit %d", exit)
	}
	exit, err = first.ExecSession(ctx, p.ID, sid1, []string{"sh", "-c", "echo secret-from-s1 > /workspace/only-in-s1.txt"}, nil, io.Discard, io.Discard)
	check(t, err)
	if exit != 0 {
		t.Fatalf("failed writing to session 1 workspace, exit %d", exit)
	}
	exit, err = first.ExecSession(ctx, p.ID, sid2, []string{"test", "!", "-e", "/workspace/only-in-s1.txt"}, nil, io.Discard, io.Discard)
	check(t, err)
	if exit != 0 {
		t.Fatalf("session 2 can see session 1 files (isolation broken), exit %d", exit)
	}

	// ExecSession attaches stdin, and closing it reaches the process as EOF.
	input, feed := io.Pipe()
	go func() {
		_, _ = io.WriteString(feed, "hello\n")
		time.Sleep(200 * time.Millisecond)
		_ = feed.Close()
	}()
	var echoed bytes.Buffer
	exit, err = first.ExecSession(ctx, p.ID, sid1, []string{"sh", "-c", "read line; echo got:$line; cat; echo eof"}, input, &echoed, io.Discard)
	_ = input.Close()
	check(t, err)
	if exit != 0 || echoed.String() != "got:hello\neof\n" {
		t.Fatalf("exec with stdin = %q, exit %d", echoed.String(), exit)
	}

	// Stop, health-check failure, and restart.
	check(t, second.StopSession(ctx, p.ID, sid1))
	check(t, second.StopSession(ctx, p.ID, sid1))
	if err := second.HealthCheckSession(ctx, p.ID, sid1); !errors.Is(err, sandbox.ErrNotRunning) {
		t.Fatalf("health check stopped session: %v", err)
	}
	check(t, second.RestartSession(ctx, p.ID, sid1))
	waitForRunner(t, ctx, second, p.ID, sid1)

	// Delete session 1 container; session 2 must remain running.
	check(t, second.RemoveSession(ctx, p.ID, sid1))
	c1After, err := second.SessionContainer(ctx, p.ID, sid1)
	check(t, err)
	if c1After.ID != "" {
		t.Fatalf("session 1 container remained after RemoveSession: %+v", c1After)
	}
	waitForRunner(t, ctx, second, p.ID, sid2)

	// Project Remove cleans up all remaining session containers.
	check(t, second.Remove(ctx, p.ID))
	found, err := engine.Find(ctx, map[string]string{docker.ManagedLabel: "true", "mobius.project.id": p.ID, "mobius.resource.type": "session"})
	check(t, err)
	if len(found) != 0 {
		t.Fatalf("session containers remain after project removal: %+v", found)
	}
}

func waitForRunner(t *testing.T, ctx context.Context, m sandbox.Manager, projectID, sessionID string) {
	t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		err := m.HealthCheckSession(deadline, projectID, sessionID)
		if err == nil {
			return
		}
		select {
		case <-deadline.Done():
			t.Fatalf("runner never became healthy: %v", err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func buildTestImage(t *testing.T, ctx context.Context, engine *docker.Backend, tag string, labels map[string]string) string {
	t.Helper()
	dockerfile := "FROM " + sandbox.BaseImageTag + "\n"
	var buildContext bytes.Buffer
	w := tar.NewWriter(&buildContext)
	check(t, w.WriteHeader(&tar.Header{Name: "Dockerfile", Mode: 0o644, Size: int64(len(dockerfile))}))
	_, err := io.WriteString(w, dockerfile)
	check(t, err)
	check(t, w.Close())
	check(t, engine.BuildImage(ctx, &buildContext, client.ImageBuildOptions{Tags: []string{tag}, Labels: labels, Remove: true}))
	image, err := engine.InspectImage(ctx, tag)
	check(t, err)
	items, err := engine.FindImages(ctx, labels)
	check(t, err)
	if len(items) != 1 || items[0].ID != image.ID {
		t.Fatalf("project image %s was not discovered by its labels: %+v", image.ID, items)
	}
	return image.ID
}

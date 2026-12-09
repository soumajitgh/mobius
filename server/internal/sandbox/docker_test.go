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
	"github.com/soumajitgh/mobius/server/internal/project"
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
	// Publishing is a later milestone. Assign the fixture image by immutable ID.
	execSQL(t, db, "UPDATE sandboxes SET base_image_id=?, image_id=?, image_tag=?, status='ready' WHERE project_id=?",
		base.ID, img, tag, p.ID)

	var starts sync.WaitGroup
	for _, m := range []sandbox.Manager{first, second, first, second} {
		starts.Go(func() {
			if err := m.EnsureRunning(ctx, p.ID); err != nil {
				t.Error(err)
			}
		})
	}
	starts.Wait()
	runtime := current(t, ctx, first, p.ID, sandbox.Running)
	labels = map[string]string{docker.ManagedLabel: "true", "mobius.project.id": p.ID, "mobius.resource.type": "runtime"}
	found, err := engine.Find(ctx, labels)
	check(t, err)
	if len(found) != 1 || found[0].ID != runtime.ContainerID || found[0].ImageID != img ||
		found[0].Name != "mobius-project-"+p.ID {
		t.Fatalf("unexpected Docker resources: %+v", found)
	}
	waitForRunner(t, ctx, first, p.ID)
	if s := current(t, ctx, first, p.ID, sandbox.Running); s.Health != sandbox.Healthy {
		t.Fatalf("runner health = %s", s.Health)
	}

	var uid bytes.Buffer
	exit, err := engine.Exec(ctx, runtime.ContainerID, []string{"id", "-u"}, &uid, io.Discard)
	check(t, err)
	if exit != 0 || strings.TrimSpace(uid.String()) == "0" || uid.Len() == 0 {
		t.Fatalf("runtime did not run as non-root: uid=%q exit=%d", uid.String(), exit)
	}
	// Exec attaches stdin, and closing it reaches the process as EOF. Session
	// turns read their request this way, and EOF cancels them.
	input, feed := io.Pipe()
	go func() {
		_, _ = io.WriteString(feed, "hello\n")
		time.Sleep(200 * time.Millisecond)
		_ = feed.Close()
	}()
	var echoed bytes.Buffer
	exit, err = first.Exec(ctx, p.ID, []string{"sh", "-c", "read line; echo got:$line; cat; echo eof"}, input, &echoed, io.Discard)
	_ = input.Close()
	check(t, err)
	if exit != 0 || echoed.String() != "got:hello\neof\n" {
		t.Fatalf("exec with stdin = %q, exit %d", echoed.String(), exit)
	}
	marker := filepath.Join(workspace.RepositoryPath(p.ID), "marker")
	check(t, os.WriteFile(marker, []byte("persistent"), 0o600))
	exit, err = engine.Exec(ctx, runtime.ContainerID, []string{"cp", "/workspace/repository/marker", "/workspace/worktrees/copied"}, io.Discard, io.Discard)
	check(t, err)
	if exit != 0 {
		t.Fatalf("workspace is not writable, exit %d", exit)
	}
	exit, err = engine.Exec(ctx, runtime.ContainerID, []string{"test", "!", "-S", "/var/run/docker.sock"}, io.Discard, io.Discard)
	check(t, err)
	if exit != 0 {
		t.Fatalf("Docker socket is accessible, exit %d", exit)
	}

	// Model a crash after Docker created a runtime but before SQLite recorded it.
	execSQL(t, db, "UPDATE sandboxes SET container_id=NULL, status='ready', health='unknown' WHERE project_id=?", p.ID)
	check(t, db.Close())
	_, recovered, _ := managers(t, openDB(t, dbPath), projectsDir, engine)
	check(t, recovered.Recover(ctx))
	if s := current(t, ctx, recovered, p.ID, sandbox.Running); s.ContainerID != runtime.ContainerID {
		t.Fatalf("recovered runtime = %s, want %s", s.ContainerID, runtime.ContainerID)
	}

	check(t, recovered.Stop(ctx, p.ID))
	check(t, recovered.Stop(ctx, p.ID))
	current(t, ctx, recovered, p.ID, sandbox.Stopped)
	if err := recovered.HealthCheck(ctx, p.ID); !errors.Is(err, sandbox.ErrNotRunning) {
		t.Fatalf("health check stopped sandbox: %v", err)
	}
	check(t, recovered.Restart(ctx, p.ID))
	waitForRunner(t, ctx, recovered, p.ID)
	check(t, recovered.Restart(ctx, p.ID))
	waitForRunner(t, ctx, recovered, p.ID)

	// Delete the container outside Mobius. EnsureRunning must recreate it with the same project workspace.
	check(t, engine.Stop(ctx, runtime.ContainerID))
	check(t, engine.Remove(ctx, runtime.ContainerID))
	check(t, recovered.Recover(ctx))
	current(t, ctx, recovered, p.ID, sandbox.Ready)
	check(t, recovered.EnsureRunning(ctx, p.ID))
	replacement := current(t, ctx, recovered, p.ID, sandbox.Running)
	if replacement.ContainerID == runtime.ContainerID {
		t.Fatal("runtime was not recreated")
	}
	waitForRunner(t, ctx, recovered, p.ID)
	var data bytes.Buffer
	exit, err = engine.Exec(ctx, replacement.ContainerID, []string{"cat", "/workspace/worktrees/copied"}, &data, io.Discard)
	check(t, err)
	if exit != 0 || data.String() != "persistent" {
		t.Fatalf("data in recreated container = %q, exit %d", data.String(), exit)
	}

	check(t, recovered.Remove(ctx, p.ID))
	found, err = engine.Find(ctx, labels)
	check(t, err)
	if len(found) != 0 {
		t.Fatalf("runtime remains after removal: %+v", found)
	}
	_, err = engine.InspectImage(ctx, img)
	check(t, err)
	_, err = os.Stat(marker)
	check(t, err)
}

func waitForRunner(t *testing.T, ctx context.Context, m sandbox.Manager, id string) {
	t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		err := m.HealthCheck(deadline, id)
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

package sandbox_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox/docker"
	"gorm.io/gorm"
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
	base, err := engine.InspectImage(ctx, sandbox.BaseImageTag)
	check(t, err)

	// Two sessions of one project, each with its own clone.
	sid1, sid2 := nanoid.New(), nanoid.New()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, sid := range []string{sid1, sid2} {
			if err := second.RemoveSession(cleanup, p.ID, sid); err != nil {
				t.Errorf("remove test session: %v", err)
			}
		}
	})
	check(t, workspace.PrepareSessionWorkspace(ctx, *p, sid1, protocol.Branch(sid1), nil))
	check(t, workspace.PrepareSessionWorkspace(ctx, *p, sid2, protocol.Branch(sid2), nil))
	// The container needs a session row to survive Recover.
	for _, sid := range []string{sid1, sid2} {
		execSQL(t, db, `INSERT INTO project_sessions(id,project_id,owner_id,profile_id,title,status,created_at,updated_at)
			VALUES(?,?,?,'p','Session','ready','','')`, sid, p.ID, uuid.NewString())
	}

	var starts sync.WaitGroup
	for _, m := range []*sandbox.Lifecycle{first, second, first, second} {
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
	if c1.ImageID != base.ID || c2.ImageID != base.ID {
		t.Fatalf("session containers do not run the base image %s: %s, %s", base.ID, c1.ImageID, c2.ImageID)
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

	// Every process starts in the session's home, with the project's
	// toolchain first on the image's PATH.
	var env bytes.Buffer
	exit, err = first.ExecSession(ctx, p.ID, sid1, []string{"sh", "-c", `printf '%s\n' "$HOME" "$PATH" "$MISE_DATA_DIR" "$CARGO_HOME"`}, nil, &env, io.Discard)
	check(t, err)
	if want := "/var/lib/mobius-session/home\n/var/lib/mobius-tools/mise/shims:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n/var/lib/mobius-tools/mise\n/var/lib/mobius-tools/cargo\n"; exit != 0 || env.String() != want {
		t.Fatalf("session environment = %q, exit %d; want %q", env.String(), exit, want)
	}
	exit, err = first.ExecSession(ctx, p.ID, sid1, []string{"sh", "-c", "test -d \"$HOME\" && mise --version"}, nil, io.Discard, io.Discard)
	check(t, err)
	if exit != 0 {
		t.Fatalf("session home or mise is missing, exit %d", exit)
	}

	// The project's sessions share its tool cache.
	exit, err = first.ExecSession(ctx, p.ID, sid1, []string{"sh", "-c", "echo shared > /var/lib/mobius-tools/probe"}, nil, io.Discard, io.Discard)
	check(t, err)
	if exit != 0 {
		t.Fatalf("tool cache is not writable, exit %d", exit)
	}
	if got, err := os.ReadFile(filepath.Join(workspace.ProjectTools(p.ID), "probe")); err != nil || string(got) != "shared\n" {
		t.Fatalf("tool cache on the host = %q, %v", got, err)
	}
	exit, err = first.ExecSession(ctx, p.ID, sid2, []string{"grep", "-q", "shared", "/var/lib/mobius-tools/probe"}, nil, io.Discard, io.Discard)
	check(t, err)
	if exit != 0 {
		t.Fatalf("session 2 does not share the project's tool cache, exit %d", exit)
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

	// A stopped container keeps its files and starts again on demand.
	check(t, second.StopSession(ctx, p.ID, sid1))
	check(t, second.StopSession(ctx, p.ID, sid1))
	if c, err := second.SessionContainer(ctx, p.ID, sid1); err != nil || c.Running {
		t.Fatalf("stopped session container = %+v, %v", c, err)
	}
	check(t, second.EnsureSessionRunning(ctx, p.ID, sid1))
	waitForRunner(t, ctx, second, p.ID, sid1)
	capped, err := second.SessionContainer(ctx, p.ID, sid1)
	check(t, err)
	if want := sandbox.DefaultLimits(); capped.NanoCPUs != int64(want.CPUs*1e9) || capped.MemoryBytes != want.MemoryBytes {
		t.Fatalf("session container caps = %d nano-CPUs, %d bytes; want %+v", capped.NanoCPUs, capped.MemoryBytes, want)
	}

	// Other caps replace the container, keeping the workspace; 0 is uncapped.
	uncapped, err := sandbox.New(db, workspace, engine, sandbox.Limits{PIDs: 512}, nil)
	check(t, err)
	check(t, uncapped.StopSession(ctx, p.ID, sid1))
	check(t, uncapped.EnsureSessionRunning(ctx, p.ID, sid1))
	replaced, err := uncapped.SessionContainer(ctx, p.ID, sid1)
	check(t, err)
	if replaced.ID == capped.ID || replaced.NanoCPUs != 0 || replaced.MemoryBytes != 0 {
		t.Fatalf("uncapped session container = %+v, was %s", replaced, capped.ID)
	}
	waitForRunner(t, ctx, uncapped, p.ID, sid1)
	exit, err = uncapped.ExecSession(ctx, p.ID, sid1, []string{"test", "-e", "/workspace/only-in-s1.txt"}, nil, io.Discard, io.Discard)
	check(t, err)
	if exit != 0 {
		t.Fatalf("replaced container lost the session workspace, exit %d", exit)
	}

	// Delete session 1 container; session 2 must remain running.
	check(t, second.RemoveSession(ctx, p.ID, sid1))
	c1After, err := second.SessionContainer(ctx, p.ID, sid1)
	check(t, err)
	if c1After.ID != "" {
		t.Fatalf("session 1 container remained after RemoveSession: %+v", c1After)
	}
	waitForRunner(t, ctx, second, p.ID, sid2)

	// StopAll stops every running container belonging to this server while
	// keeping it for the next start, and leaves another server's containers alone.
	other := extraContainer(t, engine, base.ID, filepath.Join(dir, "elsewhere"), "session")
	check(t, second.StopAll(ctx))
	if c, err := second.SessionContainer(ctx, p.ID, sid2); err != nil || c.ID == "" || c.Running {
		t.Fatalf("session 2 container after StopAll = %+v, %v", c, err)
	}

	// Recover removes containers whose session is gone and containers left
	// by older versions, but only those with a workspace in its own projects
	// directory: another server's containers stay.
	legacy := extraContainer(t, engine, base.ID, filepath.Join(projectsDir, "legacy"), "runtime")
	execSQL(t, db, "DELETE FROM project_sessions WHERE id=?", sid2)
	check(t, second.Recover(ctx))
	if c, err := second.SessionContainer(ctx, p.ID, sid2); err != nil || c.ID != "" {
		t.Fatalf("orphan session container after Recover = %+v, %v", c, err)
	}
	if found, err := engine.Find(ctx, legacy); err != nil || len(found) != 0 {
		t.Fatalf("legacy container after Recover = %+v, %v", found, err)
	}
	if found, err := engine.Find(ctx, other); err != nil || len(found) != 1 {
		t.Fatalf("another server's container after Recover = %+v, %v", found, err)
	}
}

func TestDockerProjectImage(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_DOCKER") != "1" {
		t.Skip("run make test-sandbox to test against Docker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	engine, err := docker.New(ctx)
	check(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	// A project image built FROM the base image, and one that clears the base
	// label, as an image not built from it would lack it.
	tag := "mobius-test/derived:" + nanoid.New()
	foreign := "mobius-test/foreign:" + nanoid.New()
	buildImage(t, tag, "FROM "+sandbox.BaseImageTag+"\nENV PATH=/opt/project/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n")
	buildImage(t, foreign, "FROM "+sandbox.BaseImageTag+"\nLABEL "+sandbox.BaseLabel+"=\"\"\n")
	derived, err := engine.InspectImage(ctx, tag)
	check(t, err)
	base, err := engine.InspectImage(ctx, sandbox.BaseImageTag)
	check(t, err)

	dir := t.TempDir()
	db := openDB(t, filepath.Join(dir, "db", "mobius.db"))
	migrate(t, db)
	projectsDir := filepath.Join(dir, "projects")
	projects, err := project.New(ctx, db, projectsDir)
	check(t, err)
	workspace, err := project.NewWorkspace(projectsDir)
	check(t, err)
	images := sandbox.Images{"derived": tag, "foreign": foreign, "absent": "mobius-test/absent:" + nanoid.New()}
	m, err := sandbox.New(db, workspace, engine, sandbox.DefaultLimits(), images)
	check(t, err)

	statuses, err := m.ImageStatuses(ctx)
	check(t, err)
	if len(statuses) != 3 || statuses[0].Name != "absent" || statuses[0].Available ||
		statuses[1] != (sandbox.ImageStatus{Name: "derived", Reference: tag, Available: true}) || statuses[2].Available {
		t.Fatalf("image statuses = %+v", statuses)
	}

	p, err := projects.Create(ctx, project.CreateRequest{Name: "Project image", SandboxImage: "derived"})
	check(t, err)
	sid := nanoid.New()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := m.RemoveSession(cleanup, p.ID, sid); err != nil {
			t.Errorf("remove test session: %v", err)
		}
	})
	check(t, workspace.PrepareSessionWorkspace(ctx, *p, sid, protocol.Branch(sid), nil))
	execSQL(t, db, `INSERT INTO project_sessions(id,project_id,owner_id,profile_id,title,status,created_at,updated_at)
		VALUES(?,?,?,'p','Session','ready','','')`, sid, p.ID, uuid.NewString())

	// The session runs the project's image, with mise's shims ahead of the
	// image's own PATH.
	check(t, m.EnsureSessionRunning(ctx, p.ID, sid))
	c, err := m.SessionContainer(ctx, p.ID, sid)
	check(t, err)
	if c.ImageID != derived.ID {
		t.Fatalf("session container image = %s, want the project image %s", c.ImageID, derived.ID)
	}
	var path bytes.Buffer
	exit, err := m.ExecSession(ctx, p.ID, sid, []string{"sh", "-c", `printf %s "$PATH"`}, nil, &path, io.Discard)
	check(t, err)
	if want := "/var/lib/mobius-tools/mise/shims:/opt/project/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"; exit != 0 || path.String() != want {
		t.Fatalf("project image PATH = %q, want %q", path.String(), want)
	}

	// A tool cache removed while the session is stopped comes back empty at
	// the next start.
	check(t, m.StopSession(ctx, p.ID, sid))
	check(t, os.RemoveAll(workspace.ProjectTools(p.ID)))
	check(t, m.EnsureSessionRunning(ctx, p.ID, sid))
	exit, err = m.ExecSession(ctx, p.ID, sid, []string{"touch", "/var/lib/mobius-tools/probe"}, nil, io.Discard, io.Discard)
	check(t, err)
	if _, statErr := os.Stat(filepath.Join(workspace.ProjectTools(p.ID), "probe")); exit != 0 || statErr != nil {
		t.Fatalf("recreated tool cache: exit %d, %v", exit, statErr)
	}

	// Another image replaces the container at the next start.
	baseImage := ""
	check(t, projects.Update(ctx, p.ID, project.UpdateRequest{SandboxImage: &baseImage}))
	check(t, m.EnsureSessionRunning(ctx, p.ID, sid))
	if c, err = m.SessionContainer(ctx, p.ID, sid); err != nil || c.ImageID != base.ID {
		t.Fatalf("session container after choosing the base image = %+v, %v", c, err)
	}

	for name, want := range map[string]error{"absent": sandbox.ErrImageMissing, "foreign": sandbox.ErrNotSandboxImage, "removed": sandbox.ErrImageNotConfigured} {
		check(t, projects.Update(ctx, p.ID, project.UpdateRequest{SandboxImage: &name}))
		var imageErr *sandbox.ImageError
		if err := m.EnsureSessionRunning(ctx, p.ID, sid); !errors.Is(err, want) || !errors.As(err, &imageErr) || imageErr.Name != name {
			t.Errorf("starting with image %q = %v, want %v", name, err, want)
		}
	}
}

// buildImage builds a local image from a Dockerfile, removed when the test
// ends.
func buildImage(t *testing.T, tag, dockerfile string) {
	t.Helper()
	build := exec.CommandContext(t.Context(), "docker", "build", "--quiet", "-t", tag, "-")
	build.Stdin = strings.NewReader(dockerfile)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("docker build %s: %v\n%s", tag, err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "image", "rm", "--force", tag).Run() })
}

// extraContainer creates a stopped Mobius container with the given resource
// type and workspace, removed when the test ends. It returns its labels.
func extraContainer(t *testing.T, engine *docker.Backend, image, workspace, resource string) map[string]string {
	t.Helper()
	check(t, os.MkdirAll(workspace, 0o700))
	id := nanoid.New()
	labels := map[string]string{docker.ManagedLabel: "true", "mobius.resource.type": resource, "mobius.session.id": id, "mobius.test": id}
	check(t, engine.Create(t.Context(), docker.ContainerSpec{
		Name: "mobius-test-" + id, ImageID: image, Workspace: workspace, Labels: labels,
		NanoCPUs: 1e9, MemoryBytes: 256 << 20, PIDs: 64,
	}))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		found, err := engine.Find(ctx, labels)
		for _, c := range found {
			err = errors.Join(err, engine.Discard(ctx, c.ID))
		}
		if err != nil {
			t.Errorf("remove test container: %v", err)
		}
	})
	return labels
}

func execSQL(t *testing.T, db *gorm.DB, query string, args ...any) {
	t.Helper()
	err := db.WithContext(t.Context()).Exec(query, args...).Error
	check(t, err)
}

// waitForRunner waits until the runner in the session's container answers
// its health check.
func waitForRunner(t *testing.T, ctx context.Context, m *sandbox.Lifecycle, projectID, sessionID string) {
	t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		exit, err := m.ExecSession(deadline, projectID, sessionID, []string{"/mobius-runner", "healthcheck"}, nil, io.Discard, io.Discard)
		if err == nil && exit == 0 {
			return
		}
		select {
		case <-deadline.Done():
			t.Fatalf("runner never became healthy: exit %d, %v", exit, err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// TestDockerLogin checks CLI sign-in containers and mounts. It also pins how
// the bundled Claude Code release handles CLAUDE_SECURESTORAGE_CONFIG_DIR,
// which Anthropic does not document.
func TestDockerLogin(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_DOCKER") != "1" {
		t.Skip("run make test-sandbox to test against Docker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	engine, err := docker.New(ctx)
	check(t, err)
	t.Cleanup(func() { _ = engine.Close() })
	dir := t.TempDir()
	db := openDB(t, filepath.Join(dir, "db", "mobius.db"))
	migrate(t, db)
	projects, m, workspace := managers(t, db, filepath.Join(dir, "projects"), engine)
	root := filepath.Join(dir, "logins")
	login := filepath.Join(root, "personal")
	check(t, os.MkdirAll(login, 0o700))
	current := login
	m.UseLogins(sandbox.Logins{Roots: []string{root}, ForProfile: func(context.Context, uuid.UUID, string) (string, error) { return current, nil }})

	const credentials = `{"claudeAiOauth":{"accessToken":"fake","refreshToken":"fake","expiresAt":4102444800000,"scopes":["user:inference"],"subscriptionType":"max"}}`
	check(t, m.RunLogin(ctx, login, func(exec func(context.Context, []string, io.Reader, io.Writer) (int, error), target string) error {
		exit, err := exec(ctx, []string{"sh", "-c", `umask 077; cat > "$0/.credentials.json"`, target}, strings.NewReader(credentials), io.Discard)
		if err == nil && exit != 0 {
			err = errors.New("could not write the login directory")
		}
		return err
	}))
	loginContainers := map[string]string{docker.ManagedLabel: "true", "mobius.resource.type": "login"}
	if found, err := engine.Find(ctx, loginContainers); err != nil || len(found) != 0 {
		t.Fatalf("login containers after sign-in = %+v, %v", found, err)
	}

	p, err := projects.Create(ctx, project.CreateRequest{Name: "Login"})
	check(t, err)
	sid := nanoid.New()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := m.RemoveSession(cleanup, p.ID, sid); err != nil {
			t.Errorf("remove test session: %v", err)
		}
	})
	check(t, workspace.PrepareSessionWorkspace(ctx, *p, sid, protocol.Branch(sid), nil))
	execSQL(t, db, `INSERT INTO project_sessions(id,project_id,owner_id,profile_id,title,status,created_at,updated_at)
		VALUES(?,?,?,'p','Session','ready','','')`, sid, p.ID, uuid.NewString())
	var status bytes.Buffer
	exit, err := m.ExecSession(ctx, p.ID, sid, []string{"env", "CLAUDE_CONFIG_DIR=/tmp/claude", "CLAUDE_SECURESTORAGE_CONFIG_DIR=" + protocol.LoginPath, "claude", "auth", "status", "--json"}, nil, &status, io.Discard)
	if err != nil || exit != 0 || !strings.Contains(status.String(), `"authMethod": "claude.ai"`) {
		t.Fatalf("session does not use the mounted sign-in: exit %d, %v\n%s", exit, err, status.String())
	}

	// A session that moves to another credential loses the mount.
	current = ""
	exit, err = m.ExecSession(ctx, p.ID, sid, []string{"test", "!", "-e", protocol.LoginPath + "/.credentials.json"}, nil, io.Discard, io.Discard)
	if err != nil || exit != 0 {
		t.Fatalf("session kept the sign-in: exit %d, %v", exit, err)
	}
}

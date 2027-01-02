package session_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"gorm.io/gorm"
)

// fakeRuntime plays the runner: it reads the start request and answers with
// whatever its script writes.
type fakeRuntime struct {
	mu       sync.Mutex
	requests []protocol.StartRequest
	deleted  []string
	script   func(req protocol.StartRequest, out *json.Encoder) (int, error)
}

func (f *fakeRuntime) EnsureSessionRunning(_ context.Context, _, _ string) error { return nil }
func (f *fakeRuntime) StopSession(_ context.Context, _, _ string) error          { return nil }
func (f *fakeRuntime) RemoveSession(_ context.Context, _, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, sessionID)
	return nil
}

func (f *fakeRuntime) ExecSession(_ context.Context, _, _ string, argv []string, stdin io.Reader, stdout, _ io.Writer) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line, err := bufio.NewReader(stdin).ReadBytes('\n')
	if err != nil {
		return 1, nil
	}
	var req protocol.StartRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return 1, nil
	}
	f.requests = append(f.requests, req)
	return f.script(req, json.NewEncoder(stdout))
}

func ready(req protocol.StartRequest, out *json.Encoder) (int, error) {
	_ = out.Encode(protocol.Event{Type: "progress"}) // unknown types are skipped
	_ = out.Encode(protocol.Event{
		Type: protocol.EventReady, Workspace: protocol.WorkspaceRoot, Branch: protocol.Branch(req.Session),
		Harness: "OpenCode 2.4.5", HarnessSession: "ses_1",
	})
	return 0, nil
}

type profiles struct{}

// ResolveProfile resolves "profile" to test-model and any other ID to a model
// named after it; "missing" does not exist. IDs starting with "openai" use an
// OpenAI connection, the others an Anthropic one.
func (profiles) ResolveProfile(_ context.Context, _ uuid.UUID, id string) (llm.ResolvedProfile, error) {
	if id == "missing" {
		return llm.ResolvedProfile{}, errors.New("profile not found")
	}
	model := "test-model"
	if id != "profile" {
		model = id + "-model"
	}
	provider := "anthropic"
	if strings.HasPrefix(id, "openai") {
		provider = "openai"
	}
	return llm.ResolvedProfile{
		Profile:    llm.Profile{ID: id, Name: "Test " + id, ConnectionID: "conn", Model: model},
		Connection: llm.Connection{Metadata: llm.ConnectionMetadata{Provider: provider, AuthType: llm.AuthAPIKey}, APIKey: "sk-test"},
	}, nil
}

func setup(t *testing.T, runtime *fakeRuntime) (*session.Manager, *gorm.DB, string) {
	t.Helper()
	return setupWith(t, runtime)
}

func setupWith(t *testing.T, runtime session.Runtime, opts ...func(*session.Options)) (*session.Manager, *gorm.DB, string) {
	t.Helper()
	m, db, p, _ := setupProject(t, runtime, opts...)
	return m, db, p.ID
}

// setupProject creates a project and a session manager; the returned
// workspace lets options clone sessions from the project.
func setupProject(t *testing.T, runtime session.Runtime, opts ...func(*session.Options)) (*session.Manager, *gorm.DB, *project.Project, project.Workspace) {
	t.Helper()
	data, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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
	testOwner := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	if err := db.DB.WithContext(t.Context()).Table("users").Create(map[string]any{
		"id":            testOwner.String(),
		"name":          "Test Owner",
		"email":         "owner@example.com",
		"password_hash": "unused",
		"role":          "admin",
	}).Error; err != nil {
		t.Fatal(err)
	}
	projects, err := project.New(t.Context(), db.DB, data.ProjectsPath())
	if err != nil {
		t.Fatal(err)
	}
	p, err := projects.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := project.NewWorkspace(data.ProjectsPath())
	if err != nil {
		t.Fatal(err)
	}
	options := session.Options{Runtime: runtime, Profiles: profiles{}, Projects: projects, Workspace: workspace}
	for _, opt := range opts {
		opt(&options)
	}
	m, err := session.New(t.Context(), db.DB, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m, db.DB, p, workspace
}

var testOwnerID = uuid.MustParse("00000000-0000-0000-0000-000000000001")

func create(t *testing.T, m *session.Manager, projectID string) *session.Session {
	t.Helper()
	s, err := m.Create(t.Context(), session.CreateRequest{ProjectID: projectID, OwnerID: testOwnerID, ProfileID: "profile"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// settled waits for the session's start to finish.
func settled(t *testing.T, m *session.Manager, id string) *session.Session {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s, err := m.Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if s.Status != session.Starting {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("session start did not finish")
	return nil
}

func TestCreateStartsHarness(t *testing.T) {
	runtime := &fakeRuntime{script: ready}
	m, _, projectID := setup(t, runtime)
	s := create(t, m, projectID)
	if s.Title != session.DefaultTitle || s.Status != session.Starting {
		t.Fatalf("new session = %+v", s)
	}
	done := settled(t, m, s.ID)
	if done.Status != session.Ready || done.Harness != "OpenCode 2.4.5" || done.HarnessSessionID != "ses_1" || done.StartedAt.IsZero() || done.LastError != "" {
		t.Fatalf("started session = %+v", done)
	}
	if second := create(t, m, projectID); second.Title != session.DefaultTitle {
		t.Fatalf("second session title = %q", second.Title)
	}

	runtime.mu.Lock()
	req := runtime.requests[0]
	runtime.mu.Unlock()
	if req.Session != s.ID || req.Model != "anthropic/test-model" || req.Agent != "mobius" || req.Key != "sk-test" {
		t.Fatalf("start request = %+v", req)
	}
	if strings.Contains(string(req.Config), "sk-test") || !strings.Contains(string(req.Config), `"mobius"`) {
		t.Fatalf("harness config leaks the key or lacks the agent: %s", req.Config)
	}
	sessions, err := m.List(t.Context(), projectID)
	if err != nil || len(sessions) != 2 || sessions[0].ID != s.ID {
		t.Fatalf("List() = %+v, %v", sessions, err)
	}
}

func TestStartFailuresAndRetry(t *testing.T) {
	failures := []struct {
		script func(protocol.StartRequest, *json.Encoder) (int, error)
		want   string
	}{
		{func(_ protocol.StartRequest, out *json.Encoder) (int, error) {
			_ = out.Encode(protocol.Event{Type: protocol.EventError, Error: "provider authentication required"})
			return 1, nil
		}, "The harness could not start: provider authentication required"},
		{func(protocol.StartRequest, *json.Encoder) (int, error) { return 0, sandbox.ErrNoBaseImage }, "The sandbox image mobius/base:v1 is missing."},
		{func(protocol.StartRequest, *json.Encoder) (int, error) { return 2, nil }, "The runner exited with code 2."},
	}
	for _, failure := range failures {
		runtime := &fakeRuntime{script: failure.script}
		m, _, projectID := setup(t, runtime)
		s := settled(t, m, create(t, m, projectID).ID)
		if s.Status != session.Failed || !strings.HasPrefix(s.LastError, failure.want) {
			t.Fatalf("failed start = %q %q, want %q", s.Status, s.LastError, failure.want)
		}

		runtime.mu.Lock()
		runtime.script = ready
		runtime.mu.Unlock()
		if err := m.Start(t.Context(), s.ID); err != nil {
			t.Fatal(err)
		}
		if again := settled(t, m, s.ID); again.Status != session.Ready || again.LastError != "" {
			t.Fatalf("retried session = %+v", again)
		}
	}
}

func TestStartWhileStartingIsBusy(t *testing.T) {
	release := make(chan struct{})
	runtime := &fakeRuntime{script: func(req protocol.StartRequest, out *json.Encoder) (int, error) {
		<-release
		return ready(req, out)
	}}
	m, _, projectID := setup(t, runtime)
	s := create(t, m, projectID)
	if err := m.Start(t.Context(), s.ID); !errors.Is(err, session.ErrBusy) {
		t.Fatalf("Start while starting = %v, want ErrBusy", err)
	}
	close(release)
	settled(t, m, s.ID)
}

func TestCreateValidatesAndDeleteCleansUp(t *testing.T) {
	runtime := &fakeRuntime{script: ready}
	m, _, projectID := setup(t, runtime)
	if _, err := m.Create(t.Context(), session.CreateRequest{ProjectID: nanoid.New(), OwnerID: uuid.New(), ProfileID: "p"}); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("Create for a missing project = %v, want ErrInvalid", err)
	}
	if _, err := m.Create(t.Context(), session.CreateRequest{ProjectID: projectID, OwnerID: uuid.New()}); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("Create without a profile = %v, want ErrInvalid", err)
	}
	s := settled(t, m, create(t, m, projectID).ID)
	if err := m.Delete(t.Context(), s.ID); err != nil {
		t.Fatal(err)
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if len(runtime.deleted) != 1 || runtime.deleted[0] != s.ID {
		t.Fatalf("runner delete calls = %q", runtime.deleted)
	}
	if _, err := m.Get(t.Context(), s.ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("Get after delete = %v", err)
	}
}

func TestNewRecoversInterruptedStarts(t *testing.T) {
	runtime := &fakeRuntime{script: ready}
	m, db, projectID := setup(t, runtime)
	s := settled(t, m, create(t, m, projectID).ID)
	if err := db.WithContext(t.Context()).Table("project_sessions").Where("id = ?", s.ID).Update("status", "starting").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := session.New(t.Context(), db, session.Options{Runtime: runtime, Profiles: profiles{}}); err != nil {
		t.Fatal(err)
	}
	got, err := m.Get(t.Context(), s.ID)
	if err != nil || got.Status != session.Failed || got.LastError == "" {
		t.Fatalf("recovered session = %+v, %v", got, err)
	}
}

// setupRuntime records the toolchain installs and setup script runs, in
// order, and answers the session host like fakeRuntime. A toolchain install
// exits with toolchainExit, writing toolchainStderr.
type setupRuntime struct {
	*fakeRuntime
	setups          int
	steps           []string
	toolchainExit   int
	toolchainStderr string
}

func (r *setupRuntime) ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if argv[0] == "bash" {
		r.mu.Lock()
		defer r.mu.Unlock()
		if strings.Contains(argv[len(argv)-1], "mise install") {
			r.steps = append(r.steps, "toolchain")
			_, _ = io.WriteString(stderr, r.toolchainStderr)
			return r.toolchainExit, nil
		}
		r.steps = append(r.steps, "setup")
		r.setups++
		return 0, nil
	}
	return r.fakeRuntime.ExecSession(ctx, projectID, sessionID, argv, stdin, stdout, stderr)
}

func TestStartClonesWorkspaceAndRunsSetup(t *testing.T) {
	runtime := &setupRuntime{fakeRuntime: &fakeRuntime{script: ready}}
	m, _, p, workspace := setupProject(t, runtime)
	s := settled(t, m, create(t, m, p.ID).ID)
	if s.Status != session.Ready {
		t.Fatalf("session = %q %q", s.Status, s.LastError)
	}
	// A project without a repository starts each session in an empty one, on
	// the session's branch.
	dir := workspace.SessionWorkspace(p.ID, s.ID)
	head, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	if err != nil || strings.TrimSpace(string(head)) != "ref: refs/heads/"+protocol.Branch(s.ID) {
		t.Fatalf("session HEAD = %q, %v", head, err)
	}
	if runtime.setups != 0 {
		t.Fatal("ran a setup script the repository does not have")
	}

	// The clone survives a restart, and the repository's setup script runs.
	if err := os.MkdirAll(filepath.Join(dir, ".mobius"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".mobius", "setup.sh"), []byte("true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(t.Context(), s.ID); err != nil {
		t.Fatal(err)
	}
	if s = settled(t, m, s.ID); s.Status != session.Ready {
		t.Fatalf("restarted session = %q %q", s.Status, s.LastError)
	}
	runtime.mu.Lock()
	setups := runtime.setups
	runtime.mu.Unlock()
	if setups != 1 {
		t.Fatalf("setup script ran %d times, want 1", setups)
	}
	if _, err := os.Stat(filepath.Join(dir, ".mobius", "setup.sh")); err != nil {
		t.Fatal("the restart replaced the session's clone")
	}
}

func TestStartInstallsPinnedToolchain(t *testing.T) {
	runtime := &setupRuntime{fakeRuntime: &fakeRuntime{script: ready}}
	m, _, p, workspace := setupProject(t, runtime)
	s := settled(t, m, create(t, m, p.ID).ID)
	if s.Status != session.Ready || len(runtime.steps) != 0 {
		t.Fatalf("session without pins = %q %q, steps %v", s.Status, s.LastError, runtime.steps)
	}
	dir := workspace.SessionWorkspace(p.ID, s.ID)
	// A symlink pins nothing: only regular files count.
	if err := os.Symlink("/etc/hostname", filepath.Join(dir, "mise.toml")); err != nil {
		t.Fatal(err)
	}
	restart := func() *session.Session {
		t.Helper()
		if err := m.Start(t.Context(), s.ID); err != nil {
			t.Fatal(err)
		}
		return settled(t, m, s.ID)
	}
	if got := restart(); got.Status != session.Ready || len(runtime.steps) != 0 {
		t.Fatalf("session with a symlinked mise.toml = %q, steps %v", got.Status, runtime.steps)
	}

	// mise install runs at every start, before the setup script.
	if err := os.MkdirAll(filepath.Join(dir, ".config", "mise", "conf.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".config", "mise", "conf.d", "node.toml"), []byte("[tools]\nnode = \"22\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".mobius"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".mobius", "setup.sh"), []byte("true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got := restart(); got.Status != session.Ready {
			t.Fatalf("session with pins = %q %q", got.Status, got.LastError)
		}
	}
	if want := []string{"toolchain", "setup", "toolchain", "setup"}; !slices.Equal(runtime.steps, want) {
		t.Fatalf("start steps = %v, want %v", runtime.steps, want)
	}

	// A failed install fails the start, before the setup script, and says why.
	runtime.steps = nil
	runtime.toolchainExit, runtime.toolchainStderr = 1, "mise ERROR no such version"
	if got := restart(); got.Status != session.Failed || !strings.Contains(got.LastError, "exited with code 1: mise ERROR no such version") ||
		!slices.Equal(runtime.steps, []string{"toolchain"}) {
		t.Fatalf("failed install = %q %q, steps %v", got.Status, got.LastError, runtime.steps)
	}
	runtime.toolchainExit, runtime.toolchainStderr = 127, ""
	if got := restart(); got.Status != session.Failed || !strings.Contains(got.LastError, "has no mise") {
		t.Fatalf("image without mise = %q %q", got.Status, got.LastError)
	}
}

func TestRename(t *testing.T) {
	m, _, projectID := setup(t, &fakeRuntime{script: ready})
	s := settled(t, m, create(t, m, projectID).ID)
	if err := m.Rename(t.Context(), s.ID, "  Fix   the\tlogin page  "); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Get(t.Context(), s.ID); err != nil || got.Title != "Fix the login page" {
		t.Fatalf("renamed session = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("x", session.MaxTitleLength+1), "a\x00b"} {
		if err := m.Rename(t.Context(), s.ID, bad); !errors.Is(err, session.ErrInvalid) {
			t.Errorf("Rename(%q) = %v", bad, err)
		}
	}
	if err := m.Rename(t.Context(), s.ID, strings.Repeat("é", session.MaxTitleLength)); err != nil {
		t.Errorf("a title of %d characters was refused: %v", session.MaxTitleLength, err)
	}
	if err := m.Rename(t.Context(), nanoid.New(), "Other"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("renaming a missing session = %v", err)
	}
}

func TestSetStarred(t *testing.T) {
	m, _, projectID := setup(t, &fakeRuntime{script: ready})
	s1 := settled(t, m, create(t, m, projectID).ID)
	s2 := settled(t, m, create(t, m, projectID).ID)
	s3 := settled(t, m, create(t, m, projectID).ID)

	if s1.Starred() {
		t.Fatal("new session should not be starred")
	}

	// Star s2, then s3: s3 (most recently starred) should come first, then s2, then unstarred s1.
	if err := m.SetStarred(t.Context(), s2.ID, true); err != nil {
		t.Fatal(err)
	}
	firstStar, err := m.Get(t.Context(), s2.ID)
	if err != nil || !firstStar.Starred() {
		t.Fatalf("starred s2 = %+v, %v", firstStar, err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := m.SetStarred(t.Context(), s3.ID, true); err != nil {
		t.Fatal(err)
	}

	// Re-starring s2 must be idempotent and preserve its original starred_at timestamp.
	if err := m.SetStarred(t.Context(), s2.ID, true); err != nil {
		t.Fatal(err)
	}
	stillStarred, err := m.Get(t.Context(), s2.ID)
	if err != nil || !stillStarred.StarredAt.Equal(firstStar.StarredAt) {
		t.Fatalf("idempotent star changed timestamp: got %v, want %v (err=%v)", stillStarred.StarredAt, firstStar.StarredAt, err)
	}

	list, err := m.List(t.Context(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].ID != s3.ID || list[1].ID != s2.ID || list[2].ID != s1.ID {
		t.Fatalf("list order = [%s, %s, %s], want [%s, %s, %s]",
			list[0].ID, list[1].ID, list[2].ID, s3.ID, s2.ID, s1.ID)
	}

	// Unstarring s3 puts s2 first, then unstarred s1 and s3 in creation order.
	if err := m.SetStarred(t.Context(), s3.ID, false); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Get(t.Context(), s3.ID); err != nil || got.Starred() {
		t.Fatalf("unstarred s3 = %+v, %v", got, err)
	}
	list, err = m.List(t.Context(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].ID != s2.ID || list[1].ID != s1.ID || list[2].ID != s3.ID {
		t.Fatalf("list order after unstar = [%s, %s, %s], want [%s, %s, %s]",
			list[0].ID, list[1].ID, list[2].ID, s2.ID, s1.ID, s3.ID)
	}

	if err := m.SetStarred(t.Context(), nanoid.New(), true); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("starring a missing session = %v, want ErrNotFound", err)
	}
}

func TestClearSessionModel(t *testing.T) {
	m, _, projectID := setup(t, &fakeRuntime{script: ready})
	s := create(t, m, projectID)
	settled(t, m, s.ID)
	if err := m.ClearSessionModel(t.Context(), uuid.New(), s.ProfileID); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Get(t.Context(), s.ID); err != nil || got.ProfileID != s.ProfileID {
		t.Fatal("cleared another owner's choice", err)
	}
	if err := m.ClearSessionModel(t.Context(), s.OwnerID, s.ProfileID); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Get(t.Context(), s.ID); err != nil || got.ProfileID != "" {
		t.Fatal("model not cleared", err)
	}
	if err := m.Send(t.Context(), s.ID, "test"); !errors.Is(err, session.ErrProfileRequired) {
		t.Fatal(err)
	}
	if err := m.SetProfile(t.Context(), s.ID, s.ProfileID); err != nil {
		t.Fatal(err)
	}
}

// versions is a HarnessVersions with one installed version over the bundled one.
type versions struct {
	mu       sync.Mutex
	current  string
	leases   int
	rejected []string
}

func (v *versions) lease() func() {
	v.leases++
	return func() { v.mu.Lock(); v.leases--; v.mu.Unlock() }
}

func (v *versions) Acquire(string) (string, func()) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.current, v.lease()
}

func (v *versions) Fallback(_, failed string) (string, func(), bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if failed == "" {
		return "", nil, false
	}
	return "", v.lease(), true
}

func (v *versions) Reject(_ context.Context, kind, failed, reason string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.rejected = append(v.rejected, kind+" "+failed+": "+reason)
	v.current = ""
	return nil
}

func TestHarnessVersionFallback(t *testing.T) {
	fails := func(broken ...string) func(protocol.StartRequest, *json.Encoder) (int, error) {
		return func(req protocol.StartRequest, out *json.Encoder) (int, error) {
			if slices.Contains(broken, req.HarnessVersion) {
				_ = out.Encode(protocol.Event{Type: protocol.EventError, Error: "version " + req.HarnessVersion + " is broken"})
				return 1, nil
			}
			return ready(req, out)
		}
	}
	for _, tc := range []struct {
		name, current string
		broken        []string
		status        session.Status
		lastError     string
		started       []string
		rejected      []string
	}{
		{name: "installed version works", current: "2.0.0", status: session.Ready, started: []string{"2.0.0"}},
		{
			name: "installed version fails", current: "2.0.0", broken: []string{"2.0.0"}, status: session.Ready, started: []string{"2.0.0", ""},
			rejected: []string{"opencode 2.0.0: The harness could not start: version 2.0.0 is broken"},
		},
		{
			name: "every version fails", current: "2.0.0", broken: []string{"2.0.0", ""}, status: session.Failed, started: []string{"2.0.0", ""},
			lastError: "The harness could not start: version 2.0.0 is broken",
		},
		{name: "bundled version fails", broken: []string{""}, status: session.Failed, started: []string{""}, lastError: "The harness could not start: version  is broken"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, v := &fakeRuntime{script: fails(tc.broken...)}, &versions{current: tc.current}
			m, _, projectID := setupWith(t, rt, func(o *session.Options) { o.Versions = v })
			got := settled(t, m, create(t, m, projectID).ID)
			if got.Status != tc.status || got.LastError != tc.lastError {
				t.Errorf("session = %s %q, want %s %q", got.Status, got.LastError, tc.status, tc.lastError)
			}
			m.Close()
			var started []string
			for _, req := range rt.requests {
				started = append(started, req.HarnessVersion)
			}
			if !slices.Equal(started, tc.started) || !slices.Equal(v.rejected, tc.rejected) || v.leases != 0 {
				t.Errorf("started %q, rejected %q with %d leases left; want %q, %q", started, v.rejected, v.leases, tc.started, tc.rejected)
			}
		})
	}
}

// TestHarnessVersionConversation checks that an installed version that cannot
// load a conversation is switched back only when the version before it can.
func TestHarnessVersionConversation(t *testing.T) {
	for name, readable := range map[string]bool{"older version loads it": true, "damaged": false} {
		t.Run(name, func(t *testing.T) {
			started := false
			rt := &fakeRuntime{script: func(req protocol.StartRequest, out *json.Encoder) (int, error) {
				if !started {
					started = true
					return ready(req, out)
				}
				if req.KeepConversation {
					_ = out.Encode(protocol.Event{Type: protocol.EventError, Error: "load the conversation: unknown format"})
					return 1, nil
				}
				_ = out.Encode(protocol.Event{Type: protocol.EventReady, Harness: "OpenCode 2.4.5", HarnessSession: "ses_1", Resumed: readable})
				return 0, nil
			}}
			v := &versions{}
			m, _, projectID := setupWith(t, rt, func(o *session.Options) { o.Versions = v })
			s := settled(t, m, create(t, m, projectID).ID)
			v.mu.Lock()
			v.current = "2.0.0"
			v.mu.Unlock()
			if err := m.Send(t.Context(), s.ID, "Hello"); err != nil {
				t.Fatal(err)
			}
			idle(t, m, s.ID)
			m.Close()
			if len(rt.requests) != 3 || !rt.requests[1].KeepConversation || rt.requests[2].KeepConversation {
				t.Errorf("started %+v", rt.requests)
			}
			if (len(v.rejected) == 1) != readable {
				t.Errorf("rejected %q", v.rejected)
			}
		})
	}
}

func TestCheckRequest(t *testing.T) {
	for _, kind := range session.HarnessKinds {
		req, err := session.CheckRequest(kind)
		if err != nil || req.Harness != kind || req.Agent == "" || req.Key == "" || len(req.Config) == 0 {
			t.Errorf("CheckRequest(%s) = %+v, %v", kind, req, err)
		}
	}
}

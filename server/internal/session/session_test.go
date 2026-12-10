package session_test

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/migrations"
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
// named after it; "missing" does not exist.
func (profiles) ResolveProfile(_ context.Context, _ uuid.UUID, id string) (llm.ResolvedProfile, error) {
	if id == "missing" {
		return llm.ResolvedProfile{}, errors.New("profile not found")
	}
	model := "test-model"
	if id != "profile" {
		model = id + "-model"
	}
	return llm.ResolvedProfile{
		Profile:    llm.Profile{ID: id, Name: "Test " + id, ConnectionID: "conn", Model: model},
		Connection: llm.Connection{Metadata: llm.ConnectionMetadata{Provider: "anthropic", AuthType: llm.AuthAPIKey}, APIKey: "sk-test"},
	}, nil
}

func setup(t *testing.T, runtime *fakeRuntime) (*session.Manager, *sql.DB, string) {
	t.Helper()
	return setupWith(t, runtime)
}

func setupWith(t *testing.T, runtime session.Runtime, opts ...func(*session.Options)) (*session.Manager, *sql.DB, string) {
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
	projects, err := project.New(t.Context(), db.Pool, data.ProjectsPath())
	if err != nil {
		t.Fatal(err)
	}
	p, err := projects.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	options := session.Options{Runtime: runtime, Profiles: profiles{}}
	for _, opt := range opts {
		opt(&options)
	}
	m, err := session.New(t.Context(), db.Pool, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m, db.Pool, p.ID
}

func create(t *testing.T, m *session.Manager, projectID string) *session.Session {
	t.Helper()
	s, err := m.Create(t.Context(), session.CreateRequest{ProjectID: projectID, OwnerID: uuid.New(), ProfileID: "profile"})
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
	if s.Title != "Session 1" || s.Status != session.Starting {
		t.Fatalf("new session = %+v", s)
	}
	done := settled(t, m, s.ID)
	if done.Status != session.Ready || done.Harness != "OpenCode 2.4.5" || done.HarnessSessionID != "ses_1" || done.StartedAt.IsZero() || done.LastError != "" {
		t.Fatalf("started session = %+v", done)
	}
	if second := create(t, m, projectID); second.Title != "Session 2" {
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
		{func(protocol.StartRequest, *json.Encoder) (int, error) { return 0, sandbox.ErrUnprovisioned }, "Build the project's sandbox"},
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
	if _, err := db.Exec("UPDATE project_sessions SET status='starting' WHERE id=?", s.ID); err != nil {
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

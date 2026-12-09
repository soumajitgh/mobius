package session

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/sandbox/builder"
	"go.uber.org/zap"
)

//go:embed prompts/system.md
var systemPrompt string

// agent is the OpenCode agent sessions run as. Tools outside the list are
// denied, including directories outside the session's worktree.
var agent = builder.Agent{
	Name: "mobius", Description: "Mobius session", System: systemPrompt, Steps: 100,
	Allow: []string{"shell", "read", "glob", "grep", "edit"},
}

const (
	startTimeout  = 3 * time.Minute
	deleteTimeout = time.Minute
)

// Runtime runs runner commands in a project's sandbox.
type Runtime interface {
	Exec(ctx context.Context, projectID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)
}

type Options struct {
	Runtime  Runtime
	Profiles llm.ProfileResolver
	Logger   *zap.SugaredLogger
}

type Manager struct {
	db       *sql.DB
	runtime  Runtime
	profiles llm.ProfileResolver
	logger   *zap.SugaredLogger

	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu     sync.Mutex
	starts map[string]chan struct{}
}

// New marks starts a previous server process left unfinished as failed.
// Use the migrated pool from database.OpenSQLite.
func New(ctx context.Context, db *sql.DB, opts Options) (*Manager, error) {
	if opts.Runtime == nil || opts.Profiles == nil {
		return nil, errors.New("sessions need a runtime and a profile resolver")
	}
	if opts.Logger == nil {
		opts.Logger = zap.NewNop().Sugar()
	}
	_, err := db.ExecContext(ctx, "UPDATE project_sessions SET status=?, last_error=?, updated_at=? WHERE status=?",
		Failed, "The server stopped while the session was starting.", formatTime(time.Now()), Starting)
	if err != nil {
		return nil, fmt.Errorf("recover sessions: %w", err)
	}
	base, stop := context.WithCancel(context.WithoutCancel(ctx))
	return &Manager{
		db: db, runtime: opts.Runtime, profiles: opts.Profiles, logger: opts.Logger,
		ctx: base, stop: stop, starts: map[string]chan struct{}{},
	}, nil
}

// Close cancels running starts and waits for them to record their state.
func (m *Manager) Close() {
	m.stop()
	m.wg.Wait()
}

// Create records a session and starts it in the background.
func (m *Manager) Create(ctx context.Context, req CreateRequest) (*Session, error) {
	if !validID(req.ProjectID) || req.OwnerID == uuid.Nil || !llm.ValidID(req.ProfileID) {
		return nil, fmt.Errorf("%w: project, owner and profile are required", ErrInvalid)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return nil, errors.New("sessions are shutting down")
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := activeProject(ctx, tx, req.ProjectID); err != nil {
		return nil, err
	}
	title, err := nextTitle(ctx, tx, req.ProjectID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	s := &Session{
		ID: uuid.NewString(), ProjectID: req.ProjectID, OwnerID: req.OwnerID, ProfileID: req.ProfileID,
		Title: title, Status: Starting, CreatedAt: now, UpdatedAt: now,
	}
	if err := insertSession(ctx, tx, s); err != nil {
		return nil, fmt.Errorf("insert session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	m.launch(*s)
	return s, nil
}

// Start starts a session again, such as after a failure or a sandbox rebuild.
func (m *Manager) Start(ctx context.Context, id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return errors.New("sessions are shutting down")
	}
	if _, running := m.starts[id]; running {
		return ErrBusy
	}
	s, err := getSession(ctx, m.db, id)
	if err != nil {
		return err
	}
	s.Status, s.LastError, s.UpdatedAt = Starting, "", time.Now().UTC()
	if err := updateSession(ctx, m.db, s); err != nil {
		return err
	}
	m.launch(*s)
	return nil
}

// launch runs a start in the background. Callers hold m.mu.
func (m *Manager) launch(s Session) {
	done := make(chan struct{})
	m.starts[s.ID] = done
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(done)
		m.run(s)
	}()
}

func (m *Manager) Get(ctx context.Context, id string) (*Session, error) {
	if !validID(id) {
		return nil, ErrNotFound
	}
	return getSession(ctx, m.db, id)
}

// List returns a project's sessions, or all sessions when projectID is empty.
func (m *Manager) List(ctx context.Context, projectID string) ([]Session, error) {
	return listSessions(ctx, m.db, projectID)
}

// Delete removes the session's worktree and harness state from the sandbox
// when it can, then the session record. The session's branch is kept.
func (m *Manager) Delete(ctx context.Context, id string) error {
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	done, starting := m.starts[id]
	m.mu.Unlock()
	if starting {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	cleanup, cancel := context.WithTimeout(m.ctx, deleteTimeout)
	defer cancel()
	var stderr tail
	code, err := m.runtime.Exec(cleanup, s.ProjectID, []string{"/mobius-runner", protocol.DeleteCommand, s.ID}, nil, io.Discard, &stderr)
	if err == nil && code != 0 {
		err = fmt.Errorf("runner exited with code %d: %s", code, stderr.String())
	}
	if err != nil {
		m.logger.Warnw("remove session files; the worktree and state remain in the project workspace", "session", s.ID, "project", s.ProjectID, "error", err)
	}
	_, err = m.db.ExecContext(ctx, "DELETE FROM project_sessions WHERE id=?", s.ID)
	return err
}

// run starts the session's harness and records the outcome.
func (m *Manager) run(s Session) {
	ready, problem := m.exec(s)

	finish, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), 10*time.Second)
	defer cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.starts, s.ID)
	current, err := getSession(finish, m.db, s.ID)
	if errors.Is(err, ErrNotFound) {
		return
	}
	if err != nil {
		m.logger.Errorw("load session after start", "session", s.ID, "error", err)
		return
	}
	current.UpdatedAt = time.Now().UTC()
	if problem != "" {
		current.Status, current.LastError = Failed, problem
	} else {
		current.Status, current.LastError = Ready, ""
		current.Harness, current.HarnessSessionID, current.StartedAt = ready.Harness, ready.HarnessSession, current.UpdatedAt
	}
	if err := updateSession(finish, m.db, current); err != nil {
		m.logger.Errorw("record session start", "session", s.ID, "error", err)
	}
}

// exec runs the runner's start command. It returns the ready event, or the
// problem to show.
func (m *Manager) exec(s Session) (protocol.Event, string) {
	ctx, cancel := context.WithTimeout(m.ctx, startTimeout)
	defer cancel()
	profile, err := m.profiles.ResolveProfile(ctx, s.OwnerID, s.ProfileID)
	if err != nil {
		m.logger.Warnw("resolve session profile", "session", s.ID, "error", err)
		return protocol.Event{}, "The session's LLM profile is unavailable. Check it under Settings, then start the session again."
	}
	config, provider, err := builder.AgentConfig(profile, agent)
	if err != nil {
		return protocol.Event{}, "The session's LLM profile cannot run in a sandbox: " + err.Error() + "."
	}
	line, err := json.Marshal(protocol.StartRequest{
		Session: s.ID, Model: provider + "/" + profile.Profile.Model, Agent: agent.Name,
		Config: config, Key: profile.Connection.APIKey,
	})
	if err != nil {
		return protocol.Event{}, "The session could not be prepared."
	}

	var stdout bytes.Buffer
	var stderr tail
	code, err := m.runtime.Exec(ctx, s.ProjectID, []string{"/mobius-runner", protocol.StartCommand},
		bytes.NewReader(append(line, '\n')), &limited{w: &stdout, n: 1 << 20}, &stderr)
	ready, failure := parseEvents(stdout.Bytes())
	switch {
	case ready != nil:
		return *ready, ""
	case failure != "":
		return protocol.Event{}, "The harness could not start: " + failure
	case errors.Is(err, sandbox.ErrUnprovisioned), errors.Is(err, sandbox.ErrNotFound):
		return protocol.Event{}, "Build the project's sandbox before starting a session."
	case err != nil && strings.Contains(err.Error(), "provisioning is active"):
		return protocol.Event{}, "The project's sandbox is building. Start the session again when the build finishes."
	case m.ctx.Err() != nil:
		return protocol.Event{}, "The server stopped while the session was starting."
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return protocol.Event{}, fmt.Sprintf("The harness did not start within %s.", startTimeout)
	case err != nil:
		m.logger.Warnw("start session", "session", s.ID, "project", s.ProjectID, "error", err)
		return protocol.Event{}, "The sandbox could not start the session. Check the project's sandbox and try again."
	case code != 0 && strings.Contains(stderr.String(), "usage: mobius-runner"):
		return protocol.Event{}, "This project's sandbox image predates sessions. Pull the current base image and rebuild the sandbox."
	case code != 0:
		return protocol.Event{}, fmt.Sprintf("The runner exited with code %d. %s", code, stderr.String())
	}
	return protocol.Event{}, "The runner ended without reporting the session."
}

// parseEvents returns the first ready event, or the last error message.
func parseEvents(out []byte) (*protocol.Event, string) {
	var failure string
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		var e protocol.Event
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Type {
		case protocol.EventReady:
			return &e, ""
		case protocol.EventError:
			failure = e.Error
		}
	}
	return nil, failure
}

// limited stops copying after n bytes.
type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if len(p) > l.n {
		_, _ = l.w.Write(p[:l.n])
		l.n = 0
		return len(p), nil
	}
	l.n -= len(p)
	return l.w.Write(p)
}

// tail keeps the last bytes written to it, for error reports.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = t.b[len(t.b)-2048:]
	}
	return len(p), nil
}

func (t *tail) String() string { return strings.TrimSpace(strings.ToValidUTF8(string(t.b), "")) }

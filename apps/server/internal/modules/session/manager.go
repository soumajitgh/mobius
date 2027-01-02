package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/browser"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/editor"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/task"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/terminal"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	startTimeout  = 3 * time.Minute
	deleteTimeout = time.Minute
)

// Runtime manages per-session containers and runs commands inside them.
type Runtime interface {
	EnsureSessionRunning(ctx context.Context, projectID, sessionID string) error
	StopSession(ctx context.Context, projectID, sessionID string) error
	RemoveSession(ctx context.Context, projectID, sessionID string) error
	ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)
}

// Workspace manages host-side isolated session directories.
type Workspace interface {
	PrepareSessionWorkspace(ctx context.Context, p project.Project, sessionID, branch string, credentials func(context.Context) (*gitprovider.HTTPAuth, error)) error
	RemoveSessionWorkspace(projectID, sessionID string) error
	SessionWorkspace(projectID, sessionID string) string
	SessionState(projectID, sessionID string) string
}

// Projects finds the project a session clones.
type Projects interface {
	Get(ctx context.Context, id string) (*project.Project, error)
}

// GitCredentials supplies credentials for private repositories.
type GitCredentials interface {
	RepositoryAuth(ctx context.Context, owner uuid.UUID, remote string) (*gitprovider.HTTPAuth, error)
}

// HarnessVersions chooses the harness versions sessions run. A version is empty
// when it is the one the sandbox image bundles, and stays installed until its
// release is called.
type HarnessVersions interface {
	// Acquire returns the version to start a harness with.
	Acquire(kind string) (version string, release func())
	// Fallback returns the version to try after failed did not start, if any.
	Fallback(kind, failed string) (version string, release func(), ok bool)
	// Reject stops using failed, after the version from Fallback started.
	Reject(ctx context.Context, kind, failed, reason string) error
}

// bundledVersions runs the harness versions in the sandbox image.
type bundledVersions struct{}

func (bundledVersions) Acquire(string) (string, func())                      { return "", func() {} }
func (bundledVersions) Fallback(string, string) (string, func(), bool)       { return "", nil, false }
func (bundledVersions) Reject(context.Context, string, string, string) error { return nil }

type Options struct {
	TaskHost *TaskHost
	Runtime  Runtime
	// Workspace and Projects clone each session's repository; without them
	// sessions start with no workspace.
	Workspace Workspace
	Projects  Projects
	// Git, if set, lets sessions clone private repositories.
	Git GitCredentials
	// GitIdentity, if set, returns the owner's configured Git author name and
	// email for commits made inside session sandboxes.
	GitIdentity func(ctx context.Context, owner uuid.UUID) (name, email string)
	// Secrets, if set, resolves runtime secrets (such as Git provider tokens
	// and user/project secrets) to inject into each session host.
	Secrets  *secretstore.Registry
	Profiles llm.ProfileResolver
	// Harnesses builds harness launches from profiles, by harness kind; nil
	// means the built-in Harnesses.
	Harnesses map[string]Harness
	// Versions chooses the harness versions sessions run; nil means the ones
	// in the sandbox image.
	Versions HarnessVersions
	// Notifier, if set, hears when sessions need their owner or finish.
	Notifier Notifier
	// TitleGenerator, if set, names a session from its first user message.
	TitleGenerator TitleGenerator
	// PRDraftGenerator, if set, auto-generates pull request title, body, and
	// commit message from a session's diff.
	PRDraftGenerator PRDraftGenerator
	Logger           *zap.SugaredLogger
	// TerminalGrace is how long a shell runs with nobody watching; zero
	// means session.TerminalGrace.
	TerminalGrace time.Duration
	// BrowserViewGrace is how long a browser view streams with nobody
	// watching; zero means session.BrowserViewGrace.
	BrowserViewGrace time.Duration
	// EditorGrace is how long an idle editor stays running with no active
	// connections; zero means session.EditorGrace.
	EditorGrace time.Duration
}

type Manager struct {
	tasks       *task.Service
	db          *gorm.DB
	runtime     Runtime
	workspace   Workspace
	projects    Projects
	git         GitCredentials
	gitIdentity func(ctx context.Context, owner uuid.UUID) (name, email string)
	secrets     *secretstore.Registry
	profiles    llm.ProfileResolver
	harnesses   map[string]Harness
	versions    HarnessVersions
	notifier    Notifier
	namer       TitleGenerator
	prDrafter   PRDraftGenerator
	logger      *zap.SugaredLogger

	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu     sync.Mutex
	starts map[string]chan struct{}
	// turns holds each session's running turn.
	turns map[string]*turn
	// hosts holds each session's live session host.
	hosts map[string]*host
	// switching marks sessions switching profiles.
	switching map[string]bool
	log       eventLog

	// toolchains serializes toolchain installs per project.
	toolchains projectLocks

	term    *terminal.Manager
	browser *browser.Manager
	editor  *editor.Manager
}

// New marks starts a previous server process left unfinished as failed, and
// ends its unfinished turns.
// Use the migrated database from database.OpenSQLite.
func New(ctx context.Context, db *gorm.DB, opts Options) (*Manager, error) {
	if opts.Runtime == nil || opts.Profiles == nil {
		return nil, errors.New("sessions need a runtime and a profile resolver")
	}
	if opts.Workspace != nil && opts.Projects == nil {
		return nil, errors.New("sessions with a workspace need projects to clone")
	}
	if opts.Logger == nil {
		opts.Logger = zap.NewNop().Sugar()
	}
	if opts.Harnesses == nil {
		opts.Harnesses = Harnesses()
	}
	if opts.Versions == nil {
		opts.Versions = bundledVersions{}
	}
	if err := db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("status = ?", string(Starting)).
		Updates(map[string]any{
			"status":     string(Failed),
			"last_error": "The server stopped while the session was starting.",
			"updated_at": formatTime(time.Now()),
		}).Error; err != nil {
		return nil, fmt.Errorf("recover sessions: %w", err)
	}
	base, stop := context.WithCancel(context.WithoutCancel(ctx))
	m := &Manager{
		db: db, runtime: opts.Runtime, workspace: opts.Workspace, projects: opts.Projects, git: opts.Git, gitIdentity: opts.GitIdentity, secrets: opts.Secrets, profiles: opts.Profiles, harnesses: opts.Harnesses, versions: opts.Versions, notifier: opts.Notifier, namer: opts.TitleGenerator, prDrafter: opts.PRDraftGenerator, logger: opts.Logger,
		ctx: base, stop: stop, starts: map[string]chan struct{}{}, turns: map[string]*turn{},
		hosts: map[string]*host{}, switching: map[string]bool{},
	}
	m.term = terminal.New(terminal.Options{
		Ctx: base, WG: &m.wg, Exec: opts.Runtime.ExecSession, Grace: opts.TerminalGrace, Logger: opts.Logger,
	})
	m.browser = browser.New(browser.Options{
		Ctx: base, WG: &m.wg, Exec: opts.Runtime.ExecSession, Grace: opts.BrowserViewGrace, Logger: opts.Logger,
		OnChanged: func(id string, running bool) {
			m.publish(id, Event{Type: EventBrowserChanged, Transient: true, Browser: &BrowserStatus{Running: running}, Time: time.Now().UTC()})
		},
	})
	m.editor = editor.New(editor.Options{
		Ctx: base, WG: &m.wg, Exec: opts.Runtime.ExecSession, Grace: opts.EditorGrace,
	})
	if err := m.recoverTurns(ctx); err != nil {
		stop()
		return nil, fmt.Errorf("recover session turns: %w", err)
	}
	queue, err := task.New(ctx, db, &m.mu, taskRuntime{m}, opts.TaskHost, m.logger)
	if err != nil {
		stop()
		return nil, err
	}
	m.tasks = queue
	if opts.TaskHost != nil {
		m.wg.Add(1)
		go func() { defer m.wg.Done(); queue.Run(m.ctx) }()
	}
	return m, nil
}

// Close cancels running starts and turns and waits for them to record their
// state.
func (m *Manager) Close() {
	m.stop()
	m.wg.Wait()
}

// Create records a session and starts it in the background.
func (m *Manager) Create(ctx context.Context, req CreateRequest) (*Session, error) {
	if !validID(req.ProjectID) || req.OwnerID == uuid.Nil || !llm.ValidID(req.ProfileID) {
		return nil, fmt.Errorf("%w: project, owner and profile are required", ErrInvalid)
	}
	if req.Approval != "" && !req.Approval.valid() {
		return nil, fmt.Errorf("%w: unknown approval policy", ErrInvalid)
	}
	if req.Approval == "" {
		req.Approval = ApprovalAuto
	}
	if req.Harness == "" {
		kind, err := m.DefaultHarness(ctx, req.OwnerID)
		if err != nil {
			return nil, err
		}
		req.Harness = kind
	}
	h, ok := m.harnesses[req.Harness]
	if !ok {
		return nil, fmt.Errorf("%w: unknown harness", ErrInvalid)
	}
	if err := h.Approves(req.Approval); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	// A profile that cannot be resolved now fails the start with its own
	// message; one the harness cannot run is refused here.
	if resolved, err := m.profiles.ResolveProfile(ctx, req.OwnerID, req.ProfileID); err == nil {
		if err := h.Supports(resolved.Connection.Metadata, resolved.Profile); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrInvalid, err.Error())
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return nil, errors.New("sessions are shutting down")
	}
	var s *Session
	if err := m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := activeProject(ctx, tx, req.ProjectID); err != nil {
			return err
		}
		now := time.Now().UTC()
		s = &Session{
			ID: nanoid.New(), ProjectID: req.ProjectID, OwnerID: req.OwnerID, ProfileID: req.ProfileID,
			HarnessKind: req.Harness, Approval: req.Approval, Title: DefaultTitle, Status: Starting, CreatedAt: now, UpdatedAt: now,
		}
		if err := insertSession(ctx, tx, s); err != nil {
			return fmt.Errorf("insert session: %w", err)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	m.launch(*s)
	return s, nil
}

// Start starts a session again, such as after a failure.
func (m *Manager) Start(ctx context.Context, id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return errors.New("sessions are shutting down")
	}
	if m.busy(id) {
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
	m.publish(s.ID, Event{Type: EventStatusChanged, Transient: true, Text: string(Starting), Time: s.UpdatedAt})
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

// DeleteByProject stops and removes every session belonging to projectID.
func (m *Manager) DeleteByProject(ctx context.Context, projectID string) error {
	list, err := m.List(ctx, projectID)
	if err != nil {
		return err
	}
	for _, s := range list {
		if err := m.Delete(ctx, s.ID); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}

// Delete stops and removes the session's container and host workspace when it
// can, then deletes the session record.
func (m *Manager) Delete(ctx context.Context, id string) error {
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	done, starting := m.starts[id]
	t := m.turns[id]
	m.mu.Unlock()
	if starting {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if t != nil {
		// The session is going away; stop the runner now.
		t.cancel()
		t.kill()
		select {
		case <-t.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// The host holds the session's runner lock until it exits.
	if h := m.dropHost(id); h != nil {
		h.stop()
	}
	m.closeTerminals(id)
	m.closeBrowserViews(id)
	m.closeEditor(id)
	cleanup, cancel := context.WithTimeout(m.ctx, deleteTimeout)
	defer cancel()
	if err := m.runtime.RemoveSession(cleanup, s.ProjectID, s.ID); err != nil {
		m.logger.Warnw("remove session container", "session", s.ID, "project", s.ProjectID, "error", err)
	}
	if m.workspace != nil {
		if err := m.workspace.RemoveSessionWorkspace(s.ProjectID, s.ID); err != nil {
			m.logger.Warnw("remove session workspace", "session", s.ID, "project", s.ProjectID, "error", err)
		}
	}
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := secretstore.DeleteScopeTx(tx, secretstore.SessionScope(s.OwnerID, s.ID)); err != nil {
			return err
		}
		return tx.Where("id = ?", s.ID).Delete(&sessionRecord{}).Error
	})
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
		if ready.Commands != nil {
			current.Commands = commandsFromProtocol(ready.Commands)
		}
		if ready.PromptCapabilities != nil {
			current.PromptCapabilities = capabilitiesFromProtocol(*ready.PromptCapabilities)
		}
	}
	if err := updateSession(finish, m.db, current); err != nil {
		m.logger.Errorw("record session start", "session", s.ID, "error", err)
		return
	}
	m.publish(s.ID, Event{Type: EventStatusChanged, Transient: true, Text: string(current.Status), Time: current.UpdatedAt})
	if len(current.Commands) > 0 {
		m.publish(s.ID, Event{Type: EventCommandsUpdated, Transient: true, Commands: current.Commands, Time: current.UpdatedAt})
	}
}

// exec starts the session's host, replacing a running one, and leaves it
// running. It returns the ready event, or the problem to show.
func (m *Manager) exec(s Session) (protocol.Event, string) {
	ctx, cancel := context.WithTimeout(m.ctx, startTimeout)
	defer cancel()
	if h := m.dropHost(s.ID); h != nil {
		h.stop()
	}
	launch, _, problem := m.harnessLaunch(ctx, s)
	if problem != "" {
		return protocol.Event{}, problem
	}
	h, ready, problem := m.startHost(ctx, s, launch)
	if problem != "" {
		return protocol.Event{}, problem
	}
	m.mu.Lock()
	m.adoptHost(s.ID, s.ProjectID, h)
	m.mu.Unlock()
	return ready, ""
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

// MaxTitleLength bounds a session's title, in characters.
const MaxTitleLength = 80

// Rename changes the session's title. Surrounding space is dropped and runs
// of whitespace become one space; an empty title, one longer than
// MaxTitleLength or one with control characters is ErrInvalid.
func (m *Manager) Rename(ctx context.Context, id, title string) error {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" || utf8.RuneCountInString(title) > MaxTitleLength || !utf8.ValidString(title) ||
		strings.IndexFunc(title, unicode.IsControl) >= 0 {
		return ErrInvalid
	}
	if !validID(id) {
		return ErrNotFound
	}
	// Starts read and write the whole row under m.mu; holding it keeps them
	// from writing back the old title.
	m.mu.Lock()
	defer m.mu.Unlock()
	res := m.db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ?", id).
		Updates(map[string]any{"title": title, "updated_at": formatTime(time.Now().UTC())})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	m.publish(id, Event{Type: EventTitleChanged, Text: title, Transient: true, Time: time.Now().UTC()})
	return nil
}

// SetStarred pins or unpins a session under its project in the sidebar.
// Starring an already starred session preserves its original starred_at
// timestamp so its pin position does not jump.
func (m *Manager) SetStarred(ctx context.Context, id string, starred bool) error {
	if !validID(id) {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := formatTime(time.Now().UTC())
	var starredVal any
	if starred {
		starredVal = gorm.Expr("CASE WHEN starred_at='' THEN ? ELSE starred_at END", now)
	} else {
		starredVal = ""
	}
	res := m.db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ?", id).
		Updates(map[string]any{"starred_at": starredVal, "updated_at": now})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// launchNaming runs the session-naming workflow in the background and renames
// the session if it succeeds and the session still has DefaultTitle.
func (m *Manager) launchNaming(s Session, message string) {
	if m.namer == nil {
		return
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		ctx, cancel := context.WithTimeout(m.ctx, namingTimeout)
		defer cancel()
		title, err := m.namer.GenerateTitle(ctx, s.OwnerID, message)
		if err != nil {
			m.logger.Warnw("generate session title", "session", s.ID, "error", err)
			return
		}
		title = SanitizeTitle(title)
		if title == "" {
			return
		}
		saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(m.ctx), 5*time.Second)
		defer saveCancel()
		m.mu.Lock()
		defer m.mu.Unlock()
		res := m.db.WithContext(saveCtx).
			Model(&sessionRecord{}).
			Where("id = ? AND title = ?", s.ID, DefaultTitle).
			Updates(map[string]any{"title": title, "updated_at": formatTime(time.Now().UTC())})
		if res.Error != nil {
			m.logger.Warnw("save generated session title", "session", s.ID, "error", res.Error)
			return
		}
		if res.RowsAffected > 0 {
			m.publish(s.ID, Event{Type: EventTitleChanged, Text: title, Transient: true, Time: time.Now().UTC()})
		}
	}()
}

// ClearSessionModel leaves the session unconfigured until its owner chooses a
// replacement. The empty storage value is exposed as null on the wire.
func (m *Manager) ClearSessionModel(ctx context.Context, owner uuid.UUID, id string) error {
	return m.db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("owner_id = ? AND profile_id = ?", owner.String(), id).
		Update("profile_id", "").Error
}

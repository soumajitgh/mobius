// Package terminal manages interactive PTY shell sessions running inside
// session sandboxes, including scrollback replay and idle grace timers.
package terminal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/sessionerr"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"go.uber.org/zap"
)

const (
	// DefaultGrace is how long a shell keeps running with nobody watching
	// it, so the reader can switch tabs or reload and come back to it.
	DefaultGrace = 15 * time.Minute
	// MaxTerminals bounds the shells one session keeps.
	MaxTerminals = 5
	// scrollback is how much recent output a shell keeps to replay when
	// the reader comes back.
	scrollback = 256 << 10
	// viewBuffer is how many output chunks may wait for a slow reader
	// before it is dropped; it reconnects and replays.
	viewBuffer = 256
	// stopGrace is how long a closed shell may take to hang up before
	// its exec is cancelled.
	stopGrace = 5 * time.Second
)

// ErrLimit reports a session that already has MaxTerminals shells.
var ErrLimit = errors.New("session has too many terminals")

// ExecFunc runs a command inside a session's container with stdin/stdout/stderr.
type ExecFunc func(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)

// Info describes one of a session's shells.
type Info struct {
	ID   string
	Name string
	// Title names the program in the shell's foreground, such as bash or
	// npm; empty until the runner reports one.
	Title string
	// Running is false once the shell exited; ExitCode is then its code.
	Running   bool
	ExitCode  int
	CreatedAt time.Time
}

// Event is new output from a shell, or a new title for it.
type Event struct {
	Output []byte
	Title  string
}

// View streams one shell to one reader. A new view of the same shell
// replaces the old one.
type View struct {
	// Replay is the shell's recent output, to show before Events, and
	// Title its current title.
	Replay []byte
	Title  string
	// Events carries new output and titles. It closes when the shell exits,
	// when another view replaces this one, when the reader falls behind or
	// when the view closes; Ended says which.
	Events <-chan Event

	out    chan Event
	t      *shell
	reason string
}

// Ended reports why Output closed: "exited" with the shell's exit code,
// "replaced", "slow", "closed" or "detached". Call it after Events closes.
func (v *View) Ended() (reason string, exitCode int) {
	v.t.mu.Lock()
	defer v.t.mu.Unlock()
	return v.reason, v.t.exitCode
}

// Input sends keystrokes or pasted text to the shell.
func (v *View) Input(p []byte) error {
	for len(p) > 0 {
		n := min(len(p), protocol.MaxTerminalFrame)
		if err := v.t.send(protocol.TerminalInput, p[:n]); err != nil {
			return err
		}
		p = p[n:]
	}
	return nil
}

// Resize tells the shell the reader's terminal size.
func (v *View) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return sessionerr.ErrInvalid
	}
	return v.t.send(protocol.TerminalResize, protocol.ResizePayload(cols, rows))
}

// Close detaches the view. The shell keeps running for DefaultGrace.
func (v *View) Close() {
	t := v.t
	t.mu.Lock()
	defer t.mu.Unlock()
	t.detach(v, "detached")
}

// Options configures a terminal Manager.
type Options struct {
	Ctx    context.Context
	WG     *sync.WaitGroup
	Exec   ExecFunc
	Grace  time.Duration
	Logger *zap.SugaredLogger
}

// Manager tracks active PTY shells across sessions.
type Manager struct {
	ctx    context.Context
	wg     *sync.WaitGroup
	exec   ExecFunc
	grace  time.Duration
	logger *zap.SugaredLogger

	mu        sync.Mutex
	terminals map[string][]*shell
	seq       map[string]int
}

// New creates a terminal manager.
func New(opts Options) *Manager {
	grace := opts.Grace
	if grace <= 0 {
		grace = DefaultGrace
	}
	logger := opts.Logger
	if logger == nil {
		logger = zap.NewNop().Sugar()
	}
	return &Manager{
		ctx:       opts.Ctx,
		wg:        opts.WG,
		exec:      opts.Exec,
		grace:     grace,
		logger:    logger,
		terminals: map[string][]*shell{},
		seq:       map[string]int{},
	}
}

// Open starts a shell in the given ready session's sandbox.
func (m *Manager) Open(projectID, sessionID string) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.terminals[sessionID]) >= MaxTerminals {
		return Info{}, ErrLimit
	}
	m.seq[sessionID]++
	stdin, input := io.Pipe()
	execCtx, cancel := context.WithCancel(m.ctx)
	t := &shell{
		id: nanoid.New(), sessionID: sessionID, name: fmt.Sprintf("Shell %d", m.seq[sessionID]),
		created: time.Now().UTC(), input: input, cancel: cancel, running: true,
		grace: m.grace,
	}
	t.onIdle = func() { _ = m.Close(t.sessionID, t.id) }
	m.terminals[sessionID] = append(m.terminals[sessionID], t)
	t.mu.Lock()
	t.arm()
	t.mu.Unlock()

	stopInput := context.AfterFunc(execCtx, func() { _ = input.Close() })
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		defer stopInput()
		var stderr tailBuf
		code, err := m.exec(execCtx, projectID, sessionID, []string{"/mobius-runner", protocol.TerminalCommand}, stdin, t, &stderr)
		stdin.CloseWithError(io.ErrClosedPipe)
		if err != nil && execCtx.Err() == nil {
			m.logger.Warnw("session terminal", "session", sessionID, "error", err, "stderr", stderr.String())
			code = -1
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		t.running, t.exitCode = false, code
		if v := t.view; v != nil {
			t.detach(v, "exited")
		}
	}()
	return t.info(), nil
}

// List returns the session's shells, oldest first.
func (m *Manager) List(sessionID string) []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Info
	for _, t := range m.terminals[sessionID] {
		out = append(out, t.info())
	}
	return out
}

// Attach opens a view of one of the session's shells, replacing any other view.
func (m *Manager) Attach(sessionID, id string) (*View, error) {
	t := m.find(sessionID, id)
	if t == nil {
		return nil, sessionerr.ErrNotFound
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, sessionerr.ErrNotFound
	}
	if old := t.view; old != nil {
		t.detach(old, "replaced")
	}
	v := &View{Replay: slices.Clone(t.scroll), Title: t.title, out: make(chan Event, viewBuffer), t: t}
	v.Events = v.out
	if t.idle != nil {
		t.idle.Stop()
	}
	t.view = v
	if !t.running {
		t.detach(v, "exited")
	}
	return v, nil
}

// Close ends one of the session's shells and forgets it.
func (m *Manager) Close(sessionID, id string) error {
	m.mu.Lock()
	list := m.terminals[sessionID]
	i := slices.IndexFunc(list, func(t *shell) bool { return t.id == id })
	if i < 0 {
		m.mu.Unlock()
		return sessionerr.ErrNotFound
	}
	t := list[i]
	m.terminals[sessionID] = slices.Delete(list, i, i+1)
	if len(m.terminals[sessionID]) == 0 {
		delete(m.terminals, sessionID)
	}
	m.mu.Unlock()
	t.stop()
	return nil
}

// CloseSession ends all of a session's shells.
func (m *Manager) CloseSession(sessionID string) {
	m.mu.Lock()
	list := m.terminals[sessionID]
	delete(m.terminals, sessionID)
	delete(m.seq, sessionID)
	m.mu.Unlock()
	for _, t := range list {
		t.stop()
	}
}

func (m *Manager) find(sessionID, id string) *shell {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.terminals[sessionID] {
		if t.id == id {
			return t
		}
	}
	return nil
}

type shell struct {
	id, sessionID, name string
	created             time.Time
	input               *io.PipeWriter
	cancel              context.CancelFunc
	grace               time.Duration
	onIdle              func()

	inputMu sync.Mutex

	mu       sync.Mutex
	pending  []byte
	scroll   []byte
	title    string
	view     *View
	running  bool
	exitCode int
	closed   bool
	idle     *time.Timer
}

func (t *shell) info() Info {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Info{ID: t.id, Name: t.name, Title: t.title, Running: t.running, ExitCode: t.exitCode, CreatedAt: t.created}
}

func (t *shell) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pending = append(t.pending, p...)
	for {
		r := bytes.NewReader(t.pending)
		kind, payload, err := protocol.ReadTerminalFrame(r)
		if err != nil {
			if !errors.Is(err, io.EOF) && len(t.pending) >= 5+protocol.MaxTerminalFrame {
				return 0, err
			}
			break
		}
		t.pending = t.pending[len(t.pending)-r.Len():]
		switch kind {
		case protocol.TerminalOutput:
			t.scroll = append(t.scroll, payload...)
			if over := len(t.scroll) - scrollback; over > 0 {
				t.scroll = slices.Clone(t.scroll[over:])
			}
			t.emit(Event{Output: payload})
		case protocol.TerminalTitle:
			t.title = string(payload)
			t.emit(Event{Title: t.title})
		}
	}
	if len(t.pending) == 0 {
		t.pending = nil
	}
	return len(p), nil
}

func (t *shell) emit(e Event) {
	if v := t.view; v != nil {
		select {
		case v.out <- e:
		default:
			t.detach(v, "slow")
		}
	}
}

func (t *shell) detach(v *View, reason string) {
	if t.view == v {
		t.view = nil
		t.arm()
	}
	if v.reason == "" {
		v.reason = reason
		close(v.out)
	}
}

func (t *shell) arm() {
	if t.idle != nil {
		t.idle.Stop()
	}
	if t.closed {
		return
	}
	t.idle = time.AfterFunc(t.grace, func() {
		t.mu.Lock()
		watched := t.view != nil
		t.mu.Unlock()
		if !watched {
			t.onIdle()
		}
	})
}

func (t *shell) send(kind byte, payload []byte) error {
	t.inputMu.Lock()
	defer t.inputMu.Unlock()
	return protocol.WriteTerminalFrame(t.input, kind, payload)
}

func (t *shell) stop() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	if t.idle != nil {
		t.idle.Stop()
	}
	if v := t.view; v != nil {
		t.detach(v, "closed")
	}
	t.mu.Unlock()
	_ = t.input.Close()
	time.AfterFunc(stopGrace, t.cancel)
}

type tailBuf struct{ b []byte }

func (t *tailBuf) Write(p []byte) (int, error) {
	const limit = 2048
	t.b = append(t.b, p...)
	if len(t.b) > limit {
		t.b = t.b[len(t.b)-limit:]
	}
	return len(p), nil
}

func (t *tailBuf) String() string { return string(t.b) }

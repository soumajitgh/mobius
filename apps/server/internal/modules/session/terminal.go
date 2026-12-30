package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

const (
	// TerminalGrace is how long a shell keeps running with nobody watching
	// it, so the reader can switch tabs or reload and come back to it.
	TerminalGrace = 15 * time.Minute
	// MaxTerminals bounds the shells one session keeps.
	MaxTerminals = 5
	// terminalScrollback is how much recent output a shell keeps to replay
	// when the reader comes back.
	terminalScrollback = 256 << 10
	// terminalViewBuffer is how many output chunks may wait for a slow
	// reader before it is dropped; it reconnects and replays.
	terminalViewBuffer = 256
	// terminalStopGrace is how long a closed shell may take to hang up
	// before its exec is cancelled.
	terminalStopGrace = 5 * time.Second
)

// ErrTerminalLimit reports a session that already has MaxTerminals shells.
var ErrTerminalLimit = errors.New("session has too many terminals")

// TerminalInfo describes one of a session's shells.
type TerminalInfo struct {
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

// terminal is a shell running in a session's sandbox. It outlives the
// browser connections that show it, and ends when it exits, when it is
// closed, or after TerminalGrace with nobody watching.
type terminal struct {
	id, sessionID, name string
	created             time.Time
	input               *io.PipeWriter
	cancel              context.CancelFunc
	// grace is how long the shell runs unwatched; then onIdle closes it.
	grace  time.Duration
	onIdle func()

	// inputMu keeps frames whole when several writers send input.
	inputMu sync.Mutex

	mu sync.Mutex
	// pending holds a frame the runner has only partly written.
	pending  []byte
	scroll   []byte
	title    string
	view     *TerminalView
	running  bool
	exitCode int
	closed   bool
	idle     *time.Timer
}

func (t *terminal) info() TerminalInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	return TerminalInfo{ID: t.id, Name: t.name, Title: t.title, Running: t.running, ExitCode: t.exitCode, CreatedAt: t.created}
}

// Write takes the runner's frames: output joins the scrollback and a title
// names the shell; both go to the current view.
func (t *terminal) Write(p []byte) (int, error) {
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
			// Wait for the rest of the frame.
			break
		}
		t.pending = t.pending[len(t.pending)-r.Len():]
		switch kind {
		case protocol.TerminalOutput:
			t.scroll = append(t.scroll, payload...)
			if over := len(t.scroll) - terminalScrollback; over > 0 {
				t.scroll = slices.Clone(t.scroll[over:])
			}
			t.emit(TerminalEvent{Output: payload})
		case protocol.TerminalTitle:
			t.title = string(payload)
			t.emit(TerminalEvent{Title: t.title})
		}
	}
	if len(t.pending) == 0 {
		t.pending = nil
	}
	return len(p), nil
}

// emit passes an event to the current view. Callers hold t.mu.
func (t *terminal) emit(e TerminalEvent) {
	if v := t.view; v != nil {
		select {
		case v.out <- e:
		default:
			// The reader fell behind: drop it rather than the shell's output.
			t.detach(v, "slow")
		}
	}
}

// TerminalEvent is new output from a shell, or a new title for it.
type TerminalEvent struct {
	Output []byte
	Title  string
}

// detach ends v's stream; an unwatched shell starts its grace timer.
// Callers hold t.mu.
func (t *terminal) detach(v *TerminalView, reason string) {
	if t.view == v {
		t.view = nil
		t.arm()
	}
	if v.reason == "" {
		v.reason = reason
		close(v.out)
	}
}

// arm starts the shell's unwatched timer. Callers hold t.mu.
func (t *terminal) arm() {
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

// TerminalView streams one shell to one reader. A new view of the same shell
// replaces the old one.
type TerminalView struct {
	// Replay is the shell's recent output, to show before Events, and
	// Title its current title.
	Replay []byte
	Title  string
	// Events carries new output and titles. It closes when the shell exits,
	// when another view replaces this one, when the reader falls behind or
	// when the view closes; Ended says which.
	Events <-chan TerminalEvent

	out    chan TerminalEvent
	t      *terminal
	reason string
}

// Ended reports why Output closed: "exited" with the shell's exit code,
// "replaced", "slow", "closed" or "detached". Call it after Events closes.
func (v *TerminalView) Ended() (reason string, exitCode int) {
	v.t.mu.Lock()
	defer v.t.mu.Unlock()
	return v.reason, v.t.exitCode
}

// Input sends keystrokes or pasted text to the shell.
func (v *TerminalView) Input(p []byte) error {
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
func (v *TerminalView) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return ErrInvalid
	}
	return v.t.send(protocol.TerminalResize, protocol.ResizePayload(cols, rows))
}

func (t *terminal) send(kind byte, payload []byte) error {
	t.inputMu.Lock()
	defer t.inputMu.Unlock()
	return protocol.WriteTerminalFrame(t.input, kind, payload)
}

// Close detaches the view. The shell keeps running for TerminalGrace.
func (v *TerminalView) Close() {
	t := v.t
	t.mu.Lock()
	defer t.mu.Unlock()
	t.detach(v, "detached")
}

// OpenTerminal starts a shell in the session's sandbox, in its workspace.
// The session must be ready; a session has at most MaxTerminals shells.
func (m *Manager) OpenTerminal(ctx context.Context, sessionID string) (TerminalInfo, error) {
	s, err := m.Get(ctx, sessionID)
	if err != nil {
		return TerminalInfo{}, err
	}
	if s.Status != Ready {
		return TerminalInfo{}, ErrNotReady
	}
	m.termMu.Lock()
	defer m.termMu.Unlock()
	if m.terminals == nil {
		m.terminals, m.terminalSeq = map[string][]*terminal{}, map[string]int{}
	}
	if len(m.terminals[s.ID]) >= MaxTerminals {
		return TerminalInfo{}, ErrTerminalLimit
	}
	m.terminalSeq[s.ID]++
	stdin, input := io.Pipe()
	execCtx, cancel := context.WithCancel(m.ctx)
	t := &terminal{
		id: nanoid.New(), sessionID: s.ID, name: fmt.Sprintf("Shell %d", m.terminalSeq[s.ID]),
		created: time.Now().UTC(), input: input, cancel: cancel, running: true,
		grace: m.terminalGrace(),
	}
	t.onIdle = func() { _ = m.CloseTerminal(t.sessionID, t.id) }
	m.terminals[s.ID] = append(m.terminals[s.ID], t)
	t.mu.Lock()
	t.arm()
	t.mu.Unlock()

	// A cancelled exec also ends the shell's input, so nothing waits on it.
	stopInput := context.AfterFunc(execCtx, func() { _ = input.Close() })
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		defer stopInput()
		var stderr tail
		code, err := m.runtime.ExecSession(execCtx, s.ProjectID, s.ID, []string{"/mobius-runner", protocol.TerminalCommand}, stdin, t, &stderr)
		// Input written after the shell ended fails instead of blocking.
		stdin.CloseWithError(io.ErrClosedPipe)
		if err != nil && execCtx.Err() == nil {
			m.logger.Warnw("session terminal", "session", s.ID, "error", err, "stderr", stderr.String())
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

// Terminals lists the session's shells, oldest first.
func (m *Manager) Terminals(sessionID string) []TerminalInfo {
	m.termMu.Lock()
	defer m.termMu.Unlock()
	var out []TerminalInfo
	for _, t := range m.terminals[sessionID] {
		out = append(out, t.info())
	}
	return out
}

// AttachTerminal opens a view of one of the session's shells, replacing any
// other view of it. A shell that exited still replays its output.
func (m *Manager) AttachTerminal(sessionID, id string) (*TerminalView, error) {
	t := m.terminal(sessionID, id)
	if t == nil {
		return nil, ErrNotFound
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, ErrNotFound
	}
	if old := t.view; old != nil {
		t.detach(old, "replaced")
	}
	v := &TerminalView{Replay: slices.Clone(t.scroll), Title: t.title, out: make(chan TerminalEvent, terminalViewBuffer), t: t}
	v.Events = v.out
	if t.idle != nil {
		t.idle.Stop()
	}
	t.view = v
	if !t.running {
		// The shell already ended: replay its output and keep it for the
		// grace period.
		t.detach(v, "exited")
	}
	return v, nil
}

// CloseTerminal ends one of the session's shells and forgets it.
func (m *Manager) CloseTerminal(sessionID, id string) error {
	m.termMu.Lock()
	list := m.terminals[sessionID]
	i := slices.IndexFunc(list, func(t *terminal) bool { return t.id == id })
	if i < 0 {
		m.termMu.Unlock()
		return ErrNotFound
	}
	t := list[i]
	m.terminals[sessionID] = slices.Delete(list, i, i+1)
	if len(m.terminals[sessionID]) == 0 {
		delete(m.terminals, sessionID)
	}
	m.termMu.Unlock()
	t.stop()
	return nil
}

// closeTerminals ends all of a session's shells.
func (m *Manager) closeTerminals(sessionID string) {
	m.termMu.Lock()
	list := m.terminals[sessionID]
	delete(m.terminals, sessionID)
	delete(m.terminalSeq, sessionID)
	m.termMu.Unlock()
	for _, t := range list {
		t.stop()
	}
}

// stop hangs the shell up and cancels its exec if it does not end soon.
func (t *terminal) stop() {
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
	time.AfterFunc(terminalStopGrace, t.cancel)
}

func (m *Manager) terminal(sessionID, id string) *terminal {
	m.termMu.Lock()
	defer m.termMu.Unlock()
	for _, t := range m.terminals[sessionID] {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (m *Manager) terminalGrace() time.Duration {
	if m.termGrace > 0 {
		return m.termGrace
	}
	return TerminalGrace
}

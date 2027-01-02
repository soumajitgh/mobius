// Package browser manages live browser screencast hubs and per-viewer streams
// for coding sessions.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"go.uber.org/zap"
)

const (
	// DefaultGrace is how long a session's browser view keeps streaming with
	// nobody watching, so a viewer that reconnects gets a picture at once.
	DefaultGrace = 30 * time.Second
	// thumbInterval is the shortest time between two frames a thumbnail viewer gets.
	thumbInterval = 500 * time.Millisecond
	// stopGrace is how long a view may take to end once its input closes
	// before its exec is cancelled.
	stopGrace = 5 * time.Second
)

// Frame sizes the runner captures: the browser window's size for a full
// view, and a quarter of each side for thumbnails only.
var (
	fullConfig  = protocol.BrowserViewConfig{MaxWidth: 1280, MaxHeight: 720, Quality: 70}
	thumbConfig = protocol.BrowserViewConfig{MaxWidth: 320, MaxHeight: 180, Quality: 60}
)

// ErrNotRunning reports a session whose browser is not running.
var ErrNotRunning = errors.New("the session's browser is not running")

// ErrViewEnded reports a browser view that stopped streaming, because the
// session's sandbox stopped.
var ErrViewEnded = errors.New("the browser view ended")

// ExecFunc runs a command inside a session's container.
type ExecFunc func(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)

// Status says whether a session's browser runs.
type Status struct {
	Running bool `json:"running"`
}

// Mode is how much of the browser a viewer wants.
type Mode string

const (
	// Thumbnail is a small picture at most twice a second.
	Thumbnail Mode = "thumbnail"
	// Full is the window's size, every frame the browser draws.
	Full Mode = "full"
)

// Valid reports whether m names a mode.
func (m Mode) Valid() bool { return m == Thumbnail || m == Full }

// Tab is one open page of a session's browser.
type Tab struct {
	ID    string
	URL   string
	Title string
}

// State is what a session's browser shows: whether it runs, its tabs, and the
// active tab the view follows.
type State struct {
	Running bool
	Tabs    []Tab
	Active  string
}

// Frame is one JPEG picture of the tab the view follows.
type Frame struct {
	Tab    string
	Width  int
	Height int
	Time   time.Time
	JPEG   []byte
}

// Update is the next thing a viewer shows: a new state or a new frame.
type Update struct {
	State *State
	Frame *Frame
}

// Viewer is one viewer's stream of a session's browser.
type Viewer interface {
	Next(ctx context.Context) (Update, error)
	SetMode(mode Mode)
	Close()
}

// Options configures a browser Manager.
type Options struct {
	Ctx       context.Context
	WG        *sync.WaitGroup
	Exec      ExecFunc
	Grace     time.Duration
	OnChanged func(sessionID string, running bool)
	Logger    *zap.SugaredLogger
}

// Manager tracks running browsers and live view hubs across sessions.
type Manager struct {
	ctx       context.Context
	wg        *sync.WaitGroup
	exec      ExecFunc
	grace     time.Duration
	onChanged func(sessionID string, running bool)
	logger    *zap.SugaredLogger

	mu      sync.Mutex
	running map[string]bool
	hubs    map[string]*hub
}

// New creates a browser manager.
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
		onChanged: opts.OnChanged,
		logger:    logger,
		running:   map[string]bool{},
		hubs:      map[string]*hub{},
	}
}

// Running reports whether the session's browser runs, as last reported.
func (m *Manager) Running(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running[sessionID]
}

// Note records a browser start or stop and notifies OnChanged if state changed.
func (m *Manager) Note(sessionID string, running bool) {
	m.mu.Lock()
	changed := m.running[sessionID] != running
	if running {
		m.running[sessionID] = true
	} else {
		delete(m.running, sessionID)
	}
	m.mu.Unlock()
	if changed && m.onChanged != nil {
		m.onChanged(sessionID, running)
	}
}

// Attach opens a viewer for a running session browser.
func (m *Manager) Attach(projectID, sessionID string, mode Mode) (Viewer, error) {
	if !m.Running(sessionID) {
		return nil, ErrNotRunning
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.hubs[sessionID]
	if h == nil {
		h = m.startHub(projectID, sessionID)
		m.hubs[sessionID] = h
	}
	return h.attach(mode), nil
}

// CloseSession ends a session's browser view hub.
func (m *Manager) CloseSession(sessionID string) {
	m.mu.Lock()
	h := m.hubs[sessionID]
	if h != nil {
		delete(m.hubs, sessionID)
	}
	m.mu.Unlock()
	if h != nil {
		h.stop()
	}
}

type hub struct {
	m         *Manager
	sessionID string
	input     *io.PipeWriter
	cancel    context.CancelFunc
	done      chan struct{}
	configs   chan protocol.BrowserViewConfig

	mu      sync.Mutex
	viewers map[*View]struct{}
	state   *State
	frame   *Frame
	config  protocol.BrowserViewConfig
	idle    *time.Timer
	ended   bool
}

func (m *Manager) startHub(projectID, sessionID string) *hub {
	ctx, cancel := context.WithCancel(m.ctx)
	in, input := io.Pipe()
	out, output := io.Pipe()
	h := &hub{
		m: m, sessionID: sessionID, input: input, cancel: cancel, done: make(chan struct{}),
		configs: make(chan protocol.BrowserViewConfig, 1), viewers: map[*View]struct{}{},
	}
	m.wg.Add(3)
	go func() {
		defer m.wg.Done()
		for {
			select {
			case cfg := <-h.configs:
				raw, _ := json.Marshal(cfg)
				if protocol.WriteBrowserFrame(input, protocol.BrowserConfig, raw) != nil {
					return
				}
			case <-h.done:
				return
			}
		}
	}()
	go func() {
		defer m.wg.Done()
		var stderr tailBuf
		_, err := m.exec(ctx, projectID, sessionID, []string{"/mobius-runner", protocol.BrowserViewCommand}, in, output, &stderr)
		if err != nil && ctx.Err() == nil {
			m.logger.Warnw("browser view", "session", sessionID, "error", err, "stderr", stderr.String())
		}
		_ = output.Close()
		_ = input.Close()
	}()
	go func() {
		defer m.wg.Done()
		defer h.finish()
		for {
			kind, payload, err := protocol.ReadBrowserFrame(out)
			if err != nil {
				_, _ = io.Copy(io.Discard, out)
				return
			}
			switch kind {
			case protocol.BrowserStateFrame:
				var st protocol.BrowserState
				if json.Unmarshal(payload, &st) == nil {
					h.setState(toState(st))
				}
			case protocol.BrowserFrame:
				hdr, jpeg, err := protocol.ParseImage(payload)
				if err == nil {
					h.setFrame(&Frame{Tab: hdr.Tab, Width: hdr.Width, Height: hdr.Height, Time: time.UnixMilli(hdr.Time).UTC(), JPEG: jpeg})
				}
			}
		}
	}()
	return h
}

func toState(st protocol.BrowserState) *State {
	out := &State{Running: st.Running, Active: st.Active}
	for _, t := range st.Tabs {
		out.Tabs = append(out.Tabs, Tab{ID: t.ID, URL: t.URL, Title: t.Title})
	}
	return out
}

func (h *hub) attach(mode Mode) *View {
	v := &View{hub: h, mode: mode, wake: make(chan struct{}, 1)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.idle != nil {
		h.idle.Stop()
		h.idle = nil
	}
	h.viewers[v] = struct{}{}
	v.state, v.frame, v.ended = h.state, h.frame, h.ended
	v.signal()
	h.configureLocked()
	return v
}

func (h *hub) detach(v *View) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.viewers[v]; !ok {
		return
	}
	delete(h.viewers, v)
	if len(h.viewers) == 0 && !h.ended {
		h.idle = time.AfterFunc(h.m.grace, h.stopIfIdle)
		return
	}
	h.configureLocked()
}

func (h *hub) configureLocked() {
	cfg := thumbConfig
	for v := range h.viewers {
		if v.Mode() == Full {
			cfg = fullConfig
			break
		}
	}
	if cfg == h.config || h.ended {
		return
	}
	h.config = cfg
	select {
	case <-h.configs:
	default:
	}
	h.configs <- cfg
}

func (h *hub) setState(st *State) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state = st
	for v := range h.viewers {
		v.push(st, nil)
	}
}

func (h *hub) setFrame(f *Frame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.frame = f
	for v := range h.viewers {
		v.push(nil, f)
	}
}

func (h *hub) stopIfIdle() {
	h.m.mu.Lock()
	h.mu.Lock()
	if len(h.viewers) > 0 || h.ended {
		h.mu.Unlock()
		h.m.mu.Unlock()
		return
	}
	h.idle = nil
	if h.m.hubs[h.sessionID] == h {
		delete(h.m.hubs, h.sessionID)
	}
	h.mu.Unlock()
	h.m.mu.Unlock()
	h.stop()
}

func (h *hub) stop() {
	_ = h.input.Close()
	go func() {
		select {
		case <-h.done:
		case <-time.After(stopGrace):
			h.cancel()
		}
	}()
}

func (h *hub) finish() {
	h.m.mu.Lock()
	if h.m.hubs[h.sessionID] == h {
		delete(h.m.hubs, h.sessionID)
	}
	h.m.mu.Unlock()
	h.mu.Lock()
	h.ended = true
	if h.idle != nil {
		h.idle.Stop()
	}
	for v := range h.viewers {
		v.end()
	}
	h.mu.Unlock()
	_ = h.input.Close()
	h.cancel()
	close(h.done)
}

// View is one viewer of a session's browser.
type View struct {
	hub  *hub
	wake chan struct{}

	mu        sync.Mutex
	mode      Mode
	state     *State
	frame     *Frame
	lastFrame time.Time
	ended     bool
	closed    bool
}

// Mode returns what the viewer wants.
func (v *View) Mode() Mode {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode
}

// SetMode switches between a thumbnail and the full view.
func (v *View) SetMode(mode Mode) {
	if !mode.Valid() {
		return
	}
	v.mu.Lock()
	changed := v.mode != mode
	v.mode = mode
	v.mu.Unlock()
	if changed {
		v.signal()
	}
	v.hub.mu.Lock()
	v.hub.configureLocked()
	v.hub.mu.Unlock()
}

// Next waits for the viewer's next update.
func (v *View) Next(ctx context.Context) (Update, error) {
	for {
		v.mu.Lock()
		if v.closed {
			v.mu.Unlock()
			return Update{}, ErrViewEnded
		}
		if st := v.state; st != nil {
			v.state = nil
			v.mu.Unlock()
			return Update{State: st}, nil
		}
		var wait time.Duration
		if f := v.frame; f != nil {
			if v.mode == Thumbnail {
				wait = time.Until(v.lastFrame.Add(thumbInterval))
			}
			if wait <= 0 {
				v.frame, v.lastFrame = nil, time.Now()
				v.mu.Unlock()
				return Update{Frame: f}, nil
			}
		}
		ended := v.ended
		v.mu.Unlock()
		if ended && wait == 0 {
			return Update{}, ErrViewEnded
		}
		var timer *time.Timer
		var due <-chan time.Time
		if wait > 0 {
			timer = time.NewTimer(wait)
			due = timer.C
		}
		select {
		case <-v.wake:
		case <-due:
		case <-ctx.Done():
		}
		if timer != nil {
			timer.Stop()
		}
		if err := ctx.Err(); err != nil {
			return Update{}, err
		}
	}
}

// Close stops showing the browser to the viewer.
func (v *View) Close() {
	v.mu.Lock()
	v.closed = true
	v.mu.Unlock()
	v.signal()
	v.hub.detach(v)
}

func (v *View) push(st *State, f *Frame) {
	v.mu.Lock()
	if st != nil {
		v.state = st
	}
	if f != nil {
		v.frame = f
	}
	v.mu.Unlock()
	v.signal()
}

func (v *View) end() {
	v.mu.Lock()
	v.ended = true
	v.mu.Unlock()
	v.signal()
}

func (v *View) signal() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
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

package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

const (
	// BrowserViewGrace is how long a session's browser view keeps streaming
	// with nobody watching, so a viewer that reconnects gets a picture at
	// once.
	BrowserViewGrace = 30 * time.Second
	// browserThumbInterval is the shortest time between two frames a
	// thumbnail viewer gets.
	browserThumbInterval = 500 * time.Millisecond
	// browserStopGrace is how long a view may take to end once its input
	// closes before its exec is cancelled.
	browserStopGrace = 5 * time.Second
)

// Frame sizes the runner captures: the browser window's size for a full
// view, and a quarter of each side for thumbnails only.
var (
	browserFullConfig  = protocol.BrowserViewConfig{MaxWidth: 1280, MaxHeight: 720, Quality: 70}
	browserThumbConfig = protocol.BrowserViewConfig{MaxWidth: 320, MaxHeight: 180, Quality: 60}
)

// ErrBrowserNotRunning reports a session whose browser is not running.
var ErrBrowserNotRunning = errors.New("the session's browser is not running")

// ErrBrowserViewEnded reports a browser view that stopped streaming, because
// the session's sandbox stopped.
var ErrBrowserViewEnded = errors.New("the browser view ended")

// BrowserStatus says whether a session's browser runs.
type BrowserStatus struct {
	Running bool `json:"running"`
}

// BrowserMode is how much of the browser a viewer wants.
type BrowserMode string

const (
	// BrowserThumbnail is a small picture at most twice a second.
	BrowserThumbnail BrowserMode = "thumbnail"
	// BrowserFull is the window's size, every frame the browser draws.
	BrowserFull BrowserMode = "full"
)

// Valid reports whether m names a mode.
func (m BrowserMode) Valid() bool { return m == BrowserThumbnail || m == BrowserFull }

// BrowserTab is one open page of a session's browser.
type BrowserTab struct {
	ID    string
	URL   string
	Title string
}

// BrowserState is what a session's browser shows: whether it runs, its tabs
// and the tab the view follows.
type BrowserState struct {
	Running bool
	Tabs    []BrowserTab
	Active  string
}

// BrowserFrame is one JPEG picture of the tab the view follows.
type BrowserFrame struct {
	Tab    string
	Width  int
	Height int
	Time   time.Time
	JPEG   []byte
}

// BrowserUpdate is the next thing a viewer shows: a new state or a new frame.
type BrowserUpdate struct {
	State *BrowserState
	Frame *BrowserFrame
}

// BrowserViewer is one viewer's stream of a session's browser.
type BrowserViewer interface {
	// Next waits for the next update. It returns ErrBrowserViewEnded once
	// the view ended and the viewer has seen everything before.
	Next(ctx context.Context) (BrowserUpdate, error)
	// SetMode switches between a thumbnail and the full view.
	SetMode(mode BrowserMode)
	// Close stops showing the browser to the viewer.
	Close()
}

// BrowserRunning reports whether the session's browser runs, as its session
// host last reported.
func (m *Manager) BrowserRunning(id string) bool {
	m.browserMu.Lock()
	defer m.browserMu.Unlock()
	return m.browsers[id]
}

// noteBrowser records a browser start or stop and tells the session's
// subscribers.
func (m *Manager) noteBrowser(id string, running bool) {
	m.browserMu.Lock()
	changed := m.browsers[id] != running
	if running {
		m.browsers[id] = true
	} else {
		delete(m.browsers, id)
	}
	m.browserMu.Unlock()
	if changed {
		m.publish(id, Event{Type: EventBrowserChanged, Transient: true, Browser: &BrowserStatus{Running: running}, Time: time.Now().UTC()})
	}
}

// AttachBrowser starts showing a session's browser to a viewer. It returns
// ErrBrowserNotRunning when the session's browser does not run. Close the
// view when the viewer leaves.
func (m *Manager) AttachBrowser(ctx context.Context, sessionID string, mode BrowserMode) (BrowserViewer, error) {
	if !validID(sessionID) || !mode.Valid() {
		return nil, ErrNotFound
	}
	s, err := m.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, ErrNotFound
	}
	if !m.BrowserRunning(sessionID) {
		return nil, ErrBrowserNotRunning
	}
	m.browserMu.Lock()
	defer m.browserMu.Unlock()
	hub := m.browserHubs[sessionID]
	if hub == nil {
		hub = m.startBrowserHub(s.ProjectID, sessionID)
		m.browserHubs[sessionID] = hub
	}
	return hub.attach(mode), nil
}

// closeBrowserViews ends a session's browser view.
func (m *Manager) closeBrowserViews(sessionID string) {
	m.browserMu.Lock()
	hub := m.browserHubs[sessionID]
	if hub != nil {
		delete(m.browserHubs, sessionID)
	}
	m.browserMu.Unlock()
	if hub != nil {
		hub.stop()
	}
}

// browserHub runs one browser view in a session's sandbox and passes what it
// streams to every viewer of the session.
type browserHub struct {
	m         *Manager
	sessionID string
	input     *io.PipeWriter
	cancel    context.CancelFunc
	done      chan struct{}
	// configs holds the latest config for the runner, which one goroutine
	// writes, so configs cannot arrive out of order.
	configs chan protocol.BrowserViewConfig

	mu      sync.Mutex
	viewers map[*BrowserView]struct{}
	state   *BrowserState
	frame   *BrowserFrame
	config  protocol.BrowserViewConfig
	idle    *time.Timer
	ended   bool
}

// startBrowserHub starts the runner's browser view. Call it under browserMu.
func (m *Manager) startBrowserHub(projectID, sessionID string) *browserHub {
	ctx, cancel := context.WithCancel(m.ctx)
	in, input := io.Pipe()
	out, output := io.Pipe()
	hub := &browserHub{
		m: m, sessionID: sessionID, input: input, cancel: cancel, done: make(chan struct{}),
		configs: make(chan protocol.BrowserViewConfig, 1), viewers: map[*BrowserView]struct{}{},
	}
	m.wg.Add(3)
	go func() {
		defer m.wg.Done()
		for {
			select {
			case cfg := <-hub.configs:
				raw, _ := json.Marshal(cfg)
				if protocol.WriteBrowserFrame(input, protocol.BrowserConfig, raw) != nil {
					return
				}
			case <-hub.done:
				return
			}
		}
	}()
	go func() {
		defer m.wg.Done()
		var stderr tail
		_, err := m.runtime.ExecSession(ctx, projectID, sessionID, []string{"/mobius-runner", protocol.BrowserViewCommand}, in, output, &stderr)
		if err != nil && ctx.Err() == nil {
			m.logger.Warnw("browser view", "session", sessionID, "error", err, "stderr", stderr.String())
		}
		_ = output.Close()
		_ = input.Close()
	}()
	go func() {
		defer m.wg.Done()
		defer hub.finish()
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
					hub.setState(browserState(st))
				}
			case protocol.BrowserFrame:
				h, jpeg, err := protocol.ParseImage(payload)
				if err == nil {
					hub.setFrame(&BrowserFrame{Tab: h.Tab, Width: h.Width, Height: h.Height, Time: time.UnixMilli(h.Time).UTC(), JPEG: jpeg})
				}
			}
		}
	}()
	return hub
}

func browserState(st protocol.BrowserState) *BrowserState {
	out := &BrowserState{Running: st.Running, Active: st.Active}
	for _, t := range st.Tabs {
		out.Tabs = append(out.Tabs, BrowserTab{ID: t.ID, URL: t.URL, Title: t.Title})
	}
	return out
}

func (h *browserHub) attach(mode BrowserMode) *BrowserView {
	v := &BrowserView{hub: h, mode: mode, wake: make(chan struct{}, 1)}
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

func (h *browserHub) detach(v *BrowserView) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.viewers[v]; !ok {
		return
	}
	delete(h.viewers, v)
	if len(h.viewers) == 0 && !h.ended {
		h.idle = time.AfterFunc(h.m.browserViewGrace(), h.stopIfIdle)
		return
	}
	h.configureLocked()
}

// configureLocked captures full-size frames while anyone views the browser
// full size, and thumbnails otherwise.
func (h *browserHub) configureLocked() {
	cfg := browserThumbConfig
	for v := range h.viewers {
		if v.Mode() == BrowserFull {
			cfg = browserFullConfig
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

func (h *browserHub) setState(st *BrowserState) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state = st
	for v := range h.viewers {
		v.push(st, nil)
	}
}

func (h *browserHub) setFrame(f *BrowserFrame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.frame = f
	for v := range h.viewers {
		v.push(nil, f)
	}
}

// stopIfIdle stops the hub if no viewers remain, removing it from the manager
// first so a concurrent AttachBrowser starts a fresh hub instead of attaching
// to this dying one.
func (h *browserHub) stopIfIdle() {
	h.m.browserMu.Lock()
	h.mu.Lock()
	if len(h.viewers) > 0 || h.ended {
		h.mu.Unlock()
		h.m.browserMu.Unlock()
		return
	}
	h.idle = nil
	if h.m.browserHubs[h.sessionID] == h {
		delete(h.m.browserHubs, h.sessionID)
	}
	h.mu.Unlock()
	h.m.browserMu.Unlock()
	h.stop()
}

// stop ends the view: closing its input ends the runner, and a runner that
// does not end in time is cancelled.
func (h *browserHub) stop() {
	_ = h.input.Close()
	go func() {
		select {
		case <-h.done:
		case <-time.After(browserStopGrace):
			h.cancel()
		}
	}()
}

// finish ends every viewer once the runner's view ended.
func (h *browserHub) finish() {
	h.m.browserMu.Lock()
	if h.m.browserHubs[h.sessionID] == h {
		delete(h.m.browserHubs, h.sessionID)
	}
	h.m.browserMu.Unlock()
	h.mu.Lock()
	h.ended = true
	if h.idle != nil {
		h.idle.Stop()
	}
	for v := range h.viewers {
		v.end()
	}
	h.mu.Unlock()
	// Closing its input ends a runner whose output ended first.
	_ = h.input.Close()
	h.cancel()
	close(h.done)
}

func (m *Manager) browserViewGrace() time.Duration {
	if m.browserGrace > 0 {
		return m.browserGrace
	}
	return BrowserViewGrace
}

// BrowserView is one viewer of a session's browser. Each viewer gets the
// latest state and frame; a slow viewer skips frames instead of falling
// behind.
type BrowserView struct {
	hub  *browserHub
	wake chan struct{}

	mu        sync.Mutex
	mode      BrowserMode
	state     *BrowserState
	frame     *BrowserFrame
	lastFrame time.Time
	ended     bool
	closed    bool
}

// Mode returns what the viewer wants.
func (v *BrowserView) Mode() BrowserMode {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode
}

// SetMode switches between a thumbnail and the full view.
func (v *BrowserView) SetMode(mode BrowserMode) {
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

// Next waits for the viewer's next update. It returns ErrBrowserViewEnded
// once the view ended and the viewer has seen everything before.
func (v *BrowserView) Next(ctx context.Context) (BrowserUpdate, error) {
	for {
		v.mu.Lock()
		if v.closed {
			v.mu.Unlock()
			return BrowserUpdate{}, ErrBrowserViewEnded
		}
		if st := v.state; st != nil {
			v.state = nil
			v.mu.Unlock()
			return BrowserUpdate{State: st}, nil
		}
		var wait time.Duration
		if f := v.frame; f != nil {
			if v.mode == BrowserThumbnail {
				wait = time.Until(v.lastFrame.Add(browserThumbInterval))
			}
			if wait <= 0 {
				v.frame, v.lastFrame = nil, time.Now()
				v.mu.Unlock()
				return BrowserUpdate{Frame: f}, nil
			}
		}
		ended := v.ended
		v.mu.Unlock()
		if ended && wait == 0 {
			return BrowserUpdate{}, ErrBrowserViewEnded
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
			return BrowserUpdate{}, err
		}
	}
}

// Close stops showing the browser to the viewer.
func (v *BrowserView) Close() {
	v.mu.Lock()
	v.closed = true
	v.mu.Unlock()
	v.signal()
	v.hub.detach(v)
}

func (v *BrowserView) push(st *BrowserState, f *BrowserFrame) {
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

func (v *BrowserView) end() {
	v.mu.Lock()
	v.ended = true
	v.mu.Unlock()
	v.signal()
}

func (v *BrowserView) signal() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

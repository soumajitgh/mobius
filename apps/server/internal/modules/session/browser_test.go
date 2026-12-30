package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// fakeView plays the runner's browser view: the test writes its frames, and
// configs collects what the server asks of it.
type fakeView struct {
	out       io.Writer
	configs   chan protocol.BrowserViewConfig
	stdinEOF  chan struct{}
	allowExit chan struct{}
	exited    chan struct{}
}

func (v *fakeView) state(t *testing.T, st protocol.BrowserState) {
	t.Helper()
	raw, _ := json.Marshal(st)
	if err := protocol.WriteBrowserFrame(v.out, protocol.BrowserStateFrame, raw); err != nil {
		t.Fatal(err)
	}
}

func (v *fakeView) image(t *testing.T, tab string, body string) {
	t.Helper()
	payload, err := protocol.ImagePayload(protocol.BrowserFrameHeader{Tab: tab, Width: 320, Height: 180, Time: time.Now().UnixMilli()}, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := protocol.WriteBrowserFrame(v.out, protocol.BrowserFrame, payload); err != nil {
		t.Fatal(err)
	}
}

func (v *fakeView) config(t *testing.T) protocol.BrowserViewConfig {
	t.Helper()
	select {
	case cfg := <-v.configs:
		return cfg
	case <-time.After(5 * time.Second):
		t.Fatal("the view got no config")
		return protocol.BrowserViewConfig{}
	}
}

// browserRuntime runs session hosts that report a browser, and browser views
// the test drives.
type browserRuntime struct {
	*fakeRuntime
	views    chan *fakeView
	holdExit bool
}

func (r *browserRuntime) ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(argv) == 2 && argv[1] == protocol.BrowserViewCommand {
		v := &fakeView{
			out:       stdout,
			configs:   make(chan protocol.BrowserViewConfig, 8),
			stdinEOF:  make(chan struct{}),
			allowExit: make(chan struct{}),
			exited:    make(chan struct{}),
		}
		if !r.holdExit {
			close(v.allowExit)
		}
		defer close(v.exited)
		r.views <- v
		for {
			kind, payload, err := protocol.ReadBrowserFrame(stdin)
			if err != nil {
				close(v.stdinEOF)
				select {
				case <-v.allowExit:
				case <-ctx.Done():
				}
				return 0, nil
			}
			var cfg protocol.BrowserViewConfig
			if kind == protocol.BrowserConfig && json.Unmarshal(payload, &cfg) == nil {
				v.configs <- cfg
			}
		}
	}
	return r.fakeRuntime.ExecSession(ctx, projectID, sessionID, argv, stdin, stdout, stderr)
}

// browserHost is a host script that reports ready, then a running browser
// once start closes, and exits once release closes.
func browserHost(start, release <-chan struct{}) func(protocol.StartRequest, *json.Encoder) (int, error) {
	return func(req protocol.StartRequest, out *json.Encoder) (int, error) {
		if _, err := ready(req, out); err != nil {
			return 1, err
		}
		<-start
		_ = out.Encode(protocol.Event{Type: protocol.EventBrowser, Browser: &protocol.BrowserStatus{Running: true}})
		<-release
		return 0, nil
	}
}

func nextUpdate(t *testing.T, v session.BrowserViewer) session.BrowserUpdate {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	u, err := v.Next(ctx)
	if err != nil {
		t.Fatalf("next browser update: %v", err)
	}
	return u
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBrowserView(t *testing.T) {
	start, release := make(chan struct{}), make(chan struct{})
	runtime := &browserRuntime{fakeRuntime: &fakeRuntime{script: browserHost(start, release)}, views: make(chan *fakeView, 2)}
	m, _, projectID := setupWith(t, runtime, func(o *session.Options) { o.BrowserViewGrace = 50 * time.Millisecond })
	t.Cleanup(m.Close)
	releaseOnce := func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}
	t.Cleanup(releaseOnce)
	s := settled(t, m, create(t, m, projectID).ID)

	if _, err := m.AttachBrowser(t.Context(), s.ID, session.BrowserThumbnail); !errors.Is(err, session.ErrBrowserNotRunning) {
		t.Fatalf("attach before the browser runs = %v, want ErrBrowserNotRunning", err)
	}

	// The host's report reaches subscribers and BrowserRunning.
	events, err := m.Subscribe(t.Context(), s.ID, 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	close(start)
	select {
	case e := <-events:
		if e.Type != session.EventBrowserChanged || !e.Transient || e.Browser == nil || !e.Browser.Running {
			t.Fatalf("event = %+v, want a running browser_changed", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no browser_changed event")
	}
	if !m.BrowserRunning(s.ID) {
		t.Fatal("BrowserRunning = false after the host reported a browser")
	}

	thumb, err := m.AttachBrowser(t.Context(), s.ID, session.BrowserThumbnail)
	if err != nil {
		t.Fatal(err)
	}
	fake := <-runtime.views
	if cfg := fake.config(t); cfg.MaxWidth != 320 || cfg.MaxHeight != 180 {
		t.Fatalf("thumbnail config = %+v", cfg)
	}

	fake.state(t, protocol.BrowserState{Running: true, Tabs: []protocol.BrowserTab{{ID: "t1", URL: "https://example.com/", Title: "Example"}}, Active: "t1"})
	if u := nextUpdate(t, thumb); u.State == nil || u.State.Active != "t1" || len(u.State.Tabs) != 1 || u.State.Tabs[0].Title != "Example" {
		t.Fatalf("first update = %+v, want the state", u)
	}
	fake.image(t, "t1", "one")
	first := time.Now()
	if u := nextUpdate(t, thumb); u.Frame == nil || string(u.Frame.JPEG) != "one" || u.Frame.Width != 320 {
		t.Fatalf("second update = %+v, want frame one", u)
	}

	// A thumbnail gets at most two frames a second, and only the latest.
	fake.image(t, "t1", "two")
	fake.image(t, "t1", "three")
	waitFor(t, "frame three to arrive", func() bool { return time.Since(first) > 50*time.Millisecond })
	u := nextUpdate(t, thumb)
	if u.Frame == nil || string(u.Frame.JPEG) != "three" {
		t.Fatalf("throttled update = %+v, want frame three", u)
	}
	if gap := time.Since(first); gap < 400*time.Millisecond {
		t.Fatalf("thumbnail frames %v apart, want at least 400ms", gap)
	}

	// A new viewer sees the latest state and frame at once; a full viewer
	// switches the capture to the window's size.
	full, err := m.AttachBrowser(t.Context(), s.ID, session.BrowserFull)
	if err != nil {
		t.Fatal(err)
	}
	if cfg := fake.config(t); cfg.MaxWidth != 1280 || cfg.MaxHeight != 720 {
		t.Fatalf("full config = %+v", cfg)
	}
	if u := nextUpdate(t, full); u.State == nil || u.State.Active != "t1" {
		t.Fatalf("new viewer's first update = %+v, want the state", u)
	}
	if u := nextUpdate(t, full); u.Frame == nil || string(u.Frame.JPEG) != "three" {
		t.Fatalf("new viewer's second update = %+v, want frame three", u)
	}
	full.Close()
	if cfg := fake.config(t); cfg.MaxWidth != 320 {
		t.Fatalf("config after the full viewer left = %+v, want thumbnails", cfg)
	}
	thumb.SetMode(session.BrowserFull)
	if cfg := fake.config(t); cfg.MaxWidth != 1280 {
		t.Fatalf("config after switching to full = %+v", cfg)
	}

	// With nobody watching, the view stops after its grace period.
	thumb.Close()
	select {
	case <-fake.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the browser view kept running with nobody watching")
	}

	// The browser stops with the host.
	releaseOnce()
	waitFor(t, "the browser to stop with the host", func() bool { return !m.BrowserRunning(s.ID) })
}

func TestBrowserViewEndsWithSandbox(t *testing.T) {
	start, release := make(chan struct{}), make(chan struct{})
	close(start)
	runtime := &browserRuntime{fakeRuntime: &fakeRuntime{script: browserHost(start, release)}, views: make(chan *fakeView, 2)}
	m, _, projectID := setupWith(t, runtime)
	t.Cleanup(m.Close)
	t.Cleanup(func() { close(release) })
	s := settled(t, m, create(t, m, projectID).ID)
	waitFor(t, "the browser to run", func() bool { return m.BrowserRunning(s.ID) })

	v, err := m.AttachBrowser(t.Context(), s.ID, session.BrowserThumbnail)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	fake := <-runtime.views
	fake.state(t, protocol.BrowserState{Running: true})
	nextUpdate(t, v)
	// The exec ends as when the sandbox stops: the runner's output closes.
	fake.out.(io.Closer).Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := v.Next(ctx); !errors.Is(err, session.ErrBrowserViewEnded) {
		t.Fatalf("next after the view ended = %v, want ErrBrowserViewEnded", err)
	}
}

func TestBrowserAttachDuringIdleShutdown(t *testing.T) {
	start, release := make(chan struct{}), make(chan struct{})
	close(start)
	runtime := &browserRuntime{
		fakeRuntime: &fakeRuntime{script: browserHost(start, release)},
		views:       make(chan *fakeView, 4),
		holdExit:    true,
	}
	m, _, projectID := setupWith(t, runtime, func(o *session.Options) { o.BrowserViewGrace = 20 * time.Millisecond })
	t.Cleanup(m.Close)
	t.Cleanup(func() { close(release) })
	s := settled(t, m, create(t, m, projectID).ID)
	waitFor(t, "the browser to run", func() bool { return m.BrowserRunning(s.ID) })

	v1, err := m.AttachBrowser(t.Context(), s.ID, session.BrowserThumbnail)
	if err != nil {
		t.Fatal(err)
	}
	first := <-runtime.views
	t.Cleanup(func() {
		select {
		case <-first.allowExit:
		default:
			close(first.allowExit)
		}
	})
	first.config(t)

	// Detach so the idle timer fires and closes the first view's stdin, while
	// the first view process is still exiting.
	v1.Close()
	select {
	case <-first.stdinEOF:
	case <-time.After(5 * time.Second):
		t.Fatal("first view stdin did not close after grace period")
	}

	// Attaching during shutdown must start a fresh hub rather than joining the
	// dying one.
	v2, err := m.AttachBrowser(t.Context(), s.ID, session.BrowserThumbnail)
	if err != nil {
		t.Fatal(err)
	}
	defer v2.Close()
	var second *fakeView
	select {
	case second = <-runtime.views:
	case <-time.After(5 * time.Second):
		t.Fatal("re-attach during idle shutdown did not start a new view")
	}
	t.Cleanup(func() {
		select {
		case <-second.allowExit:
		default:
			close(second.allowExit)
		}
	})

	// Finishing the first view must not end the second viewer.
	close(first.allowExit)
	select {
	case <-first.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("first view did not exit")
	}

	second.state(t, protocol.BrowserState{Running: true, Active: "t1", Tabs: []protocol.BrowserTab{{ID: "t1", URL: "https://example.com/"}}})
	if u := nextUpdate(t, v2); u.State == nil || !u.State.Running || u.State.Active != "t1" {
		t.Fatalf("second viewer update = %+v, want running state", u)
	}
}

func TestBrowserSetModeFullWakesThrottledViewer(t *testing.T) {
	start, release := make(chan struct{}), make(chan struct{})
	close(start)
	runtime := &browserRuntime{fakeRuntime: &fakeRuntime{script: browserHost(start, release)}, views: make(chan *fakeView, 2)}
	m, _, projectID := setupWith(t, runtime, func(o *session.Options) { o.BrowserViewGrace = 20 * time.Millisecond })
	t.Cleanup(m.Close)
	t.Cleanup(func() { close(release) })
	s := settled(t, m, create(t, m, projectID).ID)
	waitFor(t, "the browser to run", func() bool { return m.BrowserRunning(s.ID) })

	// Keep another full viewer attached so switching the thumbnail viewer to
	// full does not rely on a new frame from the runner to wake Next.
	anchor, err := m.AttachBrowser(t.Context(), s.ID, session.BrowserFull)
	if err != nil {
		t.Fatal(err)
	}
	defer anchor.Close()
	fake := <-runtime.views
	fake.config(t)

	v, err := m.AttachBrowser(t.Context(), s.ID, session.BrowserThumbnail)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	fake.image(t, "t1", "one")
	if u := nextUpdate(t, v); u.Frame == nil || string(u.Frame.JPEG) != "one" {
		t.Fatalf("first update = %+v, want frame one", u)
	}

	// Send a second frame that will be throttled by the 500ms thumbnail interval.
	fake.image(t, "t1", "two")
	got := make(chan session.BrowserUpdate, 1)
	go func() {
		u, err := v.Next(t.Context())
		if err == nil {
			got <- u
		}
	}()
	time.Sleep(20 * time.Millisecond)

	switched := time.Now()
	v.SetMode(session.BrowserFull)
	select {
	case u := <-got:
		if u.Frame == nil || string(u.Frame.JPEG) != "two" {
			t.Fatalf("update after SetMode = %+v, want frame two", u)
		}
		if elapsed := time.Since(switched); elapsed > 200*time.Millisecond {
			t.Fatalf("SetMode(BrowserFull) took %v to wake throttled viewer", elapsed)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("SetMode(BrowserFull) did not wake throttled viewer")
	}
}

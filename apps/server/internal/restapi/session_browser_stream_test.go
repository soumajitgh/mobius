package restapi_test

import (
	"context"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

// fakeBrowserViewer replays updates the test queues and records modes.
type fakeBrowserViewer struct {
	updates chan session.BrowserUpdate
	mu      sync.Mutex
	modes   []session.BrowserMode
	closed  chan struct{}
}

func newFakeBrowserViewer() *fakeBrowserViewer {
	return &fakeBrowserViewer{updates: make(chan session.BrowserUpdate, 8), closed: make(chan struct{})}
}

func (v *fakeBrowserViewer) Next(ctx context.Context) (session.BrowserUpdate, error) {
	select {
	case u, ok := <-v.updates:
		if !ok {
			return session.BrowserUpdate{}, session.ErrBrowserViewEnded
		}
		return u, nil
	case <-ctx.Done():
		return session.BrowserUpdate{}, ctx.Err()
	}
}

func (v *fakeBrowserViewer) SetMode(mode session.BrowserMode) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.modes = append(v.modes, mode)
}

func (v *fakeBrowserViewer) Close() { close(v.closed) }

func (v *fakeBrowserViewer) lastMode() session.BrowserMode {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.modes) == 0 {
		return ""
	}
	return v.modes[len(v.modes)-1]
}

func (f *fakeSessionHub) BrowserRunning(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.browsers[id]
}

func (f *fakeSessionHub) AttachBrowser(_ context.Context, id string, mode session.BrowserMode) (session.BrowserViewer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.browsers[id] {
		return nil, session.ErrBrowserNotRunning
	}
	f.browser.modes = append(f.browser.modes, mode)
	return f.browser, nil
}

func TestBrowserStream(t *testing.T) {
	f := newSessionsFixture(t)
	s, _ := f.hub.Create(context.Background(), session.CreateRequest{ProjectID: f.project.ID, OwnerID: f.ownerID, ProfileID: "prof-gpt4"})
	base := "ws" + strings.TrimPrefix(f.server.URL, "http") + "/api/v1/sessions/" + s.ID
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	auth := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + f.token}}}

	// A browser that does not run ends the stream at once.
	conn, _, err := websocket.Dial(ctx, base+"/browser/stream", auth)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	var frame sessionhttp.BrowserStreamFrame
	if err := wsjson.Read(ctx, conn, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Frame != sessionhttp.Ended || frame.Reason == nil || *frame.Reason != sessionhttp.NotRunning {
		t.Fatalf("frame = %+v, want ended not_running", frame)
	}
	conn.CloseNow()

	// The session snapshot says whether the browser runs.
	f.hub.mu.Lock()
	f.hub.items[s.ID].Status = session.Ready
	f.hub.browsers = map[string]bool{s.ID: true}
	f.hub.browser = newFakeBrowserViewer()
	view := f.hub.browser
	f.hub.mu.Unlock()
	stream, _, err := websocket.Dial(ctx, base+"/stream", auth)
	if err != nil {
		t.Fatal(err)
	}
	var snap sessionhttp.SessionStreamFrame
	if err := wsjson.Read(ctx, stream, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Session == nil || !snap.Session.BrowserRunning {
		t.Fatalf("snapshot = %+v, want browser_running", snap.Session)
	}
	// A browser_changed event carries the status.
	f.hub.emit(s.ID, session.Event{Type: session.EventBrowserChanged, Transient: true, Browser: &session.BrowserStatus{Running: false}, Time: time.Now().UTC()})
	var changed sessionhttp.SessionStreamFrame
	if err := wsjson.Read(ctx, stream, &changed); err != nil {
		t.Fatal(err)
	}
	if changed.Event == nil || changed.Event.Type != "browser_changed" || changed.Event.Browser == nil || changed.Event.Browser.Running {
		t.Fatalf("browser_changed frame = %+v", changed.Event)
	}
	stream.CloseNow()

	// A bad mode is refused before the upgrade.
	if _, resp, err := websocket.Dial(ctx, base+"/browser/stream?mode=huge", auth); err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad mode: err=%v resp=%+v", err, resp)
	}

	// First-message auth, then state and image frames.
	conn, _, err = websocket.Dial(ctx, base+"/browser/stream?mode=full", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, map[string]string{"type": "auth", "token": f.token}); err != nil {
		t.Fatal(err)
	}
	drawn := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	view.updates <- session.BrowserUpdate{State: &session.BrowserState{Running: true, Active: "t1", Tabs: []session.BrowserTab{{ID: "t1", URL: "https://example.com/", Title: "Example"}}}}
	view.updates <- session.BrowserUpdate{Frame: &session.BrowserFrame{Tab: "t1", Width: 640, Height: 360, Time: drawn, JPEG: []byte{0xff, 0xd8, 0xff, 0xd9}}}

	frame = sessionhttp.BrowserStreamFrame{}
	if err := wsjson.Read(ctx, conn, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Frame != sessionhttp.State || frame.State == nil || !frame.State.Running || frame.State.Active == nil || *frame.State.Active != "t1" ||
		len(frame.State.Tabs) != 1 || frame.State.Tabs[0].Url != "https://example.com/" {
		t.Fatalf("state frame = %+v", frame)
	}
	frame = sessionhttp.BrowserStreamFrame{}
	if err := wsjson.Read(ctx, conn, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Frame != sessionhttp.Image || frame.Image == nil || frame.Image.Width != 640 || !frame.Image.Time.Equal(drawn) || string(frame.Image.Data) != "\xff\xd8\xff\xd9" {
		t.Fatalf("image frame = %+v", frame)
	}
	if got := view.lastMode(); got != session.BrowserFull {
		t.Fatalf("attach mode = %q, want full", got)
	}

	// The client switches modes.
	if err := wsjson.Write(ctx, conn, map[string]string{"type": "mode", "mode": "thumbnail"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for view.lastMode() != session.BrowserThumbnail {
		if time.Now().After(deadline) {
			t.Fatal("the mode message did not reach the view")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The view ending ends the stream.
	close(view.updates)
	frame = sessionhttp.BrowserStreamFrame{}
	if err := wsjson.Read(ctx, conn, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Frame != sessionhttp.Ended || frame.Reason == nil || *frame.Reason != sessionhttp.SandboxStopped {
		t.Fatalf("frame = %+v, want ended sandbox_stopped", frame)
	}
	if err := wsjson.Read(ctx, conn, &frame); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("after ended: %v, want a normal close", err)
	}
	select {
	case <-view.closed:
	case <-ctx.Done():
		t.Fatal("the handler did not close the view")
	}

	// A stranger's token is refused.
	if _, resp, err := websocket.Dial(ctx, base+"/browser/stream", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer nope"}}}); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token: err=%v resp=%+v", err, resp)
	}
}

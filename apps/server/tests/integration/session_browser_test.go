package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

// What the server asks the sandbox to capture for each mode.
var (
	thumbnailView = protocol.BrowserViewConfig{MaxWidth: 320, MaxHeight: 180, Quality: 60}
	fullView      = protocol.BrowserViewConfig{MaxWidth: 1280, MaxHeight: 720, Quality: 70}
)

// browserView plays the sandbox's side of one browser view.
type browserView struct {
	out     io.Writer
	configs chan protocol.BrowserViewConfig
	// exit ends the view from the sandbox's side.
	exit context.CancelFunc
}

func (v *browserView) send(t *testing.T, kind byte, payload []byte) {
	t.Helper()
	if err := protocol.WriteBrowserFrame(v.out, kind, payload); err != nil {
		t.Fatalf("write browser frame: %v", err)
	}
}

func (v *browserView) state(t *testing.T, state protocol.BrowserState) {
	t.Helper()
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	v.send(t, protocol.BrowserStateFrame, raw)
}

func (v *browserView) image(t *testing.T, header protocol.BrowserFrameHeader, jpeg string) {
	t.Helper()
	payload, err := protocol.ImagePayload(header, []byte(jpeg))
	if err != nil {
		t.Fatal(err)
	}
	v.send(t, protocol.BrowserFrame, payload)
}

// startBrowser reports that the session's browser runs and returns the views
// the server opens on it.
func startBrowser(t *testing.T, app *harness.App, id string) <-chan *browserView {
	t.Helper()
	views := make(chan *browserView, 4)
	app.Runner.SetCommandFunc(func(ctx context.Context, call harness.ExecCall, stdin io.Reader, stdout, _ io.Writer) (int, error) {
		if !slices.Contains(call.Argv, protocol.BrowserViewCommand) {
			return 0, fmt.Errorf("unexpected command %q", call.Argv)
		}
		ctx, exit := context.WithCancel(ctx)
		v := &browserView{out: stdout, configs: make(chan protocol.BrowserViewConfig, 4), exit: exit}
		go func() {
			defer exit()
			for {
				_, payload, err := protocol.ReadBrowserFrame(stdin)
				if err != nil {
					return
				}
				var config protocol.BrowserViewConfig
				if json.Unmarshal(payload, &config) == nil {
					v.configs <- config
				}
			}
		}()
		views <- v
		<-ctx.Done()
		return 0, nil
	})
	app.Runner.EmitTo(t, id, protocol.Event{Type: protocol.EventBrowser, Browser: &protocol.BrowserStatus{Running: true}})
	harness.Eventually(t, "the browser to run", func() bool { return app.Sessions.BrowserRunning(id) })
	return views
}

func browserAuth(token string) http.Header { return http.Header{"Authorization": {"Bearer " + token}} }

// signInAgain returns an access token for WebSocket handshakes.
func signInAgain(t *testing.T, app *harness.App) string {
	t.Helper()
	owner := harness.DefaultOwner()
	pair, _ := app.Login(t, owner.Email, owner.Password)
	return pair.AccessToken
}

func readBrowserFrame(t *testing.T, ws *harness.WSConn) sessionhttp.BrowserStreamFrame {
	t.Helper()
	var frame sessionhttp.BrowserStreamFrame
	ws.ReadJSON(t, harness.WaitTimeout, &frame)
	return frame
}

func expectConfig(t *testing.T, v *browserView, want protocol.BrowserViewConfig) {
	t.Helper()
	if got := harness.Receive(t, "a view config", v.configs); got != want {
		t.Errorf("view config = %+v, want %+v", got, want)
	}
}

func TestBrowserStreamForwardsView(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	token := signInAgain(t, app)
	views := startBrowser(t, app, s.Id)
	if got := harness.Decode[sessionhttp.Session](t, authed.Get(t, sessionPath(s.Id, "")), http.StatusOK); !got.BrowserRunning {
		t.Error("the session does not report its running browser")
	}

	// A viewer starts with a thumbnail.
	first := app.MustDialWS(t, sessionPath(s.Id, "/browser/stream"), browserAuth(token))
	view := harness.Receive(t, "the browser view", views)
	expectConfig(t, view, thumbnailView)

	view.state(t, protocol.BrowserState{
		Running: true, Active: "t2",
		Tabs: []protocol.BrowserTab{{ID: "t1", URL: "http://localhost:3000/", Title: "App"}, {ID: "t2", URL: "about:blank"}},
	})
	wantState := sessionhttp.BrowserStreamFrame{Frame: sessionhttp.State, State: &sessionhttp.BrowserState{
		Running: true, Active: new("t2"),
		Tabs: []sessionhttp.BrowserTab{{Id: "t1", Url: "http://localhost:3000/", Title: "App"}, {Id: "t2", Url: "about:blank"}},
	}}
	if got := readBrowserFrame(t, first); !reflect.DeepEqual(got, wantState) {
		t.Errorf("state frame = %+v, %+v", got, got.State)
	}
	drawn := time.Date(2026, time.December, 1, 12, 0, 0, 123e6, time.UTC)
	wantImage := sessionhttp.BrowserStreamFrame{Frame: sessionhttp.Image, Image: &sessionhttp.BrowserImage{
		Tab: "t2", Width: 320, Height: 180, Time: drawn, Data: []byte("\xff\xd8first"),
	}}
	view.image(t, protocol.BrowserFrameHeader{Tab: "t2", Width: 320, Height: 180, Time: drawn.UnixMilli()}, "\xff\xd8first")
	if got := readBrowserFrame(t, first); !reflect.DeepEqual(got, wantImage) {
		t.Errorf("image frame = %+v, %+v", got, got.Image)
	}

	// The viewer can ask for the full picture.
	first.WriteText(t, harness.WaitTimeout, `{"type":"mode","mode":"full"}`)
	expectConfig(t, view, fullView)

	// A second viewer shares the view and starts with what it shows now.
	second := app.MustDialWS(t, sessionPath(s.Id, "/browser/stream?mode=thumbnail"), browserAuth(token))
	if got := readBrowserFrame(t, second); !reflect.DeepEqual(got, wantState) {
		t.Errorf("second viewer's state frame = %+v", got)
	}
	if got := readBrowserFrame(t, second); !reflect.DeepEqual(got, wantImage) {
		t.Errorf("second viewer's image frame = %+v", got)
	}
	view.state(t, protocol.BrowserState{Running: true})
	for _, ws := range []*harness.WSConn{first, second} {
		if got := readBrowserFrame(t, ws); got.State == nil || got.State.Active != nil || got.State.Tabs == nil || len(got.State.Tabs) != 0 {
			t.Errorf("frame after every tab closed = %+v, %+v", got, got.State)
		}
	}

	// Once the viewer that wanted the full picture leaves, a thumbnail is enough.
	first.Close()
	expectConfig(t, view, thumbnailView)
	view.state(t, protocol.BrowserState{Running: true, Active: "t3"})
	if got := readBrowserFrame(t, second); got.State == nil || *got.State.Active != "t3" {
		t.Errorf("frame after the other viewer left = %+v", got)
	}
	if len(views) != 0 {
		t.Error("the second viewer opened another browser view")
	}
}

func TestBrowserStreamEndsWithSandbox(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	token := signInAgain(t, app)
	expectEnd := func(ws *harness.WSConn, reason sessionhttp.BrowserStreamFrameReason) {
		t.Helper()
		if got := readBrowserFrame(t, ws); got.Frame != sessionhttp.Ended || got.Reason == nil || *got.Reason != reason {
			t.Errorf("last frame = %+v, want ended with %s", got, reason)
		}
		if code := ws.ExpectClose(t, harness.WaitTimeout); code != websocket.StatusNormalClosure {
			t.Errorf("close code = %d, want %d", code, websocket.StatusNormalClosure)
		}
	}
	dial := func() *harness.WSConn {
		t.Helper()
		return app.MustDialWS(t, sessionPath(s.Id, "/browser/stream"), browserAuth(token))
	}

	expectEnd(dial(), sessionhttp.NotRunning)

	// The view ends on its own, and a viewer that returns gets a new one.
	views := startBrowser(t, app, s.Id)
	ws := dial()
	harness.Receive(t, "the browser view", views).exit()
	expectEnd(ws, sessionhttp.SandboxStopped)
	ws = dial()
	view := harness.Receive(t, "a new browser view", views)
	expectConfig(t, view, thumbnailView)

	// Stopping the sandbox ends the view and its browser.
	authed.Delete(t, sessionPath(s.Id, "/runtime")).ExpectStatus(t, http.StatusNoContent)
	expectEnd(ws, sessionhttp.SandboxStopped)
	if app.Sessions.BrowserRunning(s.Id) {
		t.Error("the browser still runs after its sandbox stopped")
	}
	expectEnd(dial(), sessionhttp.NotRunning)
}

func TestBrowserStreamChecksAccess(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithCORSOrigins("https://app.example.com"))
	path := sessionPath("0123456789ab", "/browser/stream")
	if _, resp, err := app.DialWS(t, path, nil); err == nil {
		t.Fatal("opened a stream before setup")
	} else {
		resp.ExpectProblem(t, http.StatusConflict, "onboarding_required")
	}
	_, s := startSession(t, app)
	token := signInAgain(t, app)
	views := startBrowser(t, app, s.Id)
	path = sessionPath(s.Id, "/browser/stream")
	from := func(origin string) http.Header {
		h := browserAuth(token)
		h.Set("Origin", origin)
		return h
	}

	for name, tc := range map[string]struct {
		path   string
		header http.Header
		status int
		code   string
	}{
		"foreign origin":  {path, from("https://evil.example.com"), http.StatusForbidden, "origin_forbidden"},
		"invalid token":   {path, browserAuth("wrong"), http.StatusUnauthorized, "invalid_credentials"},
		"unknown session": {sessionPath("0123456789ab", "/browser/stream"), browserAuth(token), http.StatusNotFound, "not_found"},
		"malformed ID":    {sessionPath("nope", "/browser/stream"), browserAuth(token), http.StatusNotFound, "not_found"},
		"unknown mode":    {path + "?mode=huge", browserAuth(token), http.StatusBadRequest, "invalid_input"},
	} {
		_, resp, err := app.DialWS(t, tc.path, tc.header)
		if err == nil {
			t.Errorf("%s: the stream opened", name)
			continue
		}
		resp.ExpectProblem(t, tc.status, tc.code)
	}

	// Browsers cannot set the header, so they sign in with the first message.
	for name, tc := range map[string]struct {
		path, message string
		code          websocket.StatusCode
	}{
		"wrong first message": {path, `{"type":"mode","mode":"full"}`, 4001},
		"wrong token":         {path, `{"type":"auth","token":"wrong"}`, 4001},
		"unknown session":     {sessionPath("0123456789ab", "/browser/stream"), `{"type":"auth","token":"` + token + `"}`, 4004},
	} {
		ws := app.MustDialWS(t, tc.path, nil)
		ws.WriteText(t, harness.WaitTimeout, tc.message)
		if code := ws.ExpectClose(t, harness.WaitTimeout); code != tc.code {
			t.Errorf("%s: close code = %d, want %d", name, code, tc.code)
		}
	}
	if len(views) != 0 {
		t.Fatal("a refused stream opened a browser view")
	}

	ws := app.MustDialWS(t, path+"?mode=full", http.Header{"Origin": {"https://app.example.com"}})
	ws.WriteText(t, harness.WaitTimeout, `{"type":"auth","token":"`+token+`"}`)
	view := harness.Receive(t, "the browser view", views)
	expectConfig(t, view, fullView)
	view.state(t, protocol.BrowserState{Running: true, Active: "t1"})
	if got := readBrowserFrame(t, ws); got.State == nil || *got.State.Active != "t1" {
		t.Errorf("frame after signing in = %+v", got)
	}

	// Another account's session looks like a missing one.
	other := app.SeedOtherUser(t)
	if err := app.DB.Exec(`UPDATE project_sessions SET owner_id = ? WHERE id = ?`, other.String(), s.Id).Error; err != nil {
		t.Fatal(err)
	}
	if _, resp, err := app.DialWS(t, path, browserAuth(token)); err == nil {
		t.Error("opened another account's browser")
	} else {
		resp.ExpectProblem(t, http.StatusNotFound, "not_found")
	}
}

func TestBrowserStreamRejectsUnexpectedMessages(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, s := startSession(t, app)
	token := signInAgain(t, app)
	views := startBrowser(t, app, s.Id)
	for _, message := range []string{`{"type":"click"}`, `{"type":"mode"}`, `{"type":"mode","mode":"huge"}`} {
		ws := app.MustDialWS(t, sessionPath(s.Id, "/browser/stream"), browserAuth(token))
		ws.WriteText(t, harness.WaitTimeout, message)
		if code := ws.ExpectClose(t, harness.WaitTimeout); code != websocket.StatusPolicyViolation {
			t.Errorf("%s: close code = %d, want %d", message, code, websocket.StatusPolicyViolation)
		}
	}
	// The view stays open for a viewer that reconnects, and none of the messages
	// changed it.
	view := harness.Receive(t, "the browser view", views)
	expectConfig(t, view, thumbnailView)
	if len(views) != 0 || len(view.configs) != 0 {
		t.Errorf("opened %d more views, %d more configs", len(views), len(view.configs))
	}
}

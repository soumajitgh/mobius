package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// EditorStub plays the editor runner and OpenVSCode Server of every session
// sandbox. It serves HTTP over the same multiplexed pipe as the real runner.
type EditorStub struct {
	handler http.Handler

	mu      sync.Mutex
	failure string
	delay   time.Duration
	starts  []protocol.EditorRequest
	running map[string]func()
}

// StubEditors makes session sandboxes run handler as their web editor. It
// replaces SetCommandFunc.
func (a *App) StubEditors(handler http.Handler) *EditorStub {
	e := &EditorStub{handler: handler, running: map[string]func(){}}
	a.Runner.SetCommandFunc(func(ctx context.Context, call ExecCall, stdin io.Reader, stdout, _ io.Writer) (int, error) {
		if !slices.Contains(call.Argv, protocol.EditorCommand) {
			return 0, nil
		}
		return e.run(ctx, call.SessionID, stdin, stdout)
	})
	return e
}

// FailStarts makes editors that start later report message instead of getting
// ready. An empty message repairs them.
func (e *EditorStub) FailStarts(message string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failure = message
}

// DelayStarts makes editors that start later take at least d to get ready, so
// that launches sent together overlap.
func (e *EditorStub) DelayStarts(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.delay = d
}

// Starts returns the requests that started editors, including failed starts.
func (e *EditorStub) Starts() []protocol.EditorRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.starts)
}

// Running reports whether a session's editor is running.
func (e *EditorStub) Running(sessionID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running[sessionID] != nil
}

// Crash ends the running editor of a session.
func (e *EditorStub) Crash(t *testing.T, sessionID string) {
	t.Helper()
	e.mu.Lock()
	stop := e.running[sessionID]
	e.mu.Unlock()
	if stop == nil {
		t.Fatalf("session %s has no running editor", sessionID)
	}
	stop()
}

func (e *EditorStub) run(ctx context.Context, sessionID string, stdin io.Reader, stdout io.Writer) (int, error) {
	in := bufio.NewReader(stdin)
	line, err := in.ReadBytes('\n')
	if err != nil {
		return 1, nil
	}
	var req protocol.EditorRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return 1, nil
	}
	e.mu.Lock()
	e.starts = append(e.starts, req)
	failure, delay := e.failure, e.delay
	e.mu.Unlock()
	select {
	case <-time.After(delay):
	case <-ctx.Done():
		return 1, nil
	}
	if err := json.NewEncoder(stdout).Encode(protocol.EditorReady{Ready: failure == "", Error: failure}); err != nil || failure != "" {
		return 1, nil
	}

	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	mux, err := yamux.Server(editorPipe{Reader: in, Writer: stdout, stdin: stdin, stdout: stdout}, cfg)
	if err != nil {
		return 1, err
	}
	stop := func() { _ = mux.Close() }
	defer context.AfterFunc(ctx, stop)()
	e.mu.Lock()
	e.running[sessionID] = stop
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.running, sessionID)
		e.mu.Unlock()
	}()
	// Serve returns when the server closes the tunnel or the editor crashes.
	server := &http.Server{Handler: e.handler}
	defer server.Close()
	_ = server.Serve(mux)
	return 0, nil
}

// editorPipe is the runner's end of the exec pipes.
type editorPipe struct {
	io.Reader
	io.Writer
	stdin, stdout any
}

func (p editorPipe) Close() error {
	var errs []error
	for _, end := range []any{p.stdin, p.stdout} {
		if c, ok := end.(io.Closer); ok {
			errs = append(errs, c.Close())
		}
	}
	return errors.Join(errs...)
}

// WithCookieJar returns a copy of Client that stores and sends cookies as a
// browser does.
func (c *Client) WithCookieJar(t *testing.T) *Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	cp := c.clone()
	hc := *c.http
	hc.Jar = jar
	cp.http = &hc
	return cp
}

// GetAt answers a GET request with the wall clock set to at, for code that reads
// the time directly instead of using app.Clock. It stops the session manager
// first, because only this request may use the database during the time jump.
// Requests that reach a sandbox do not work.
func (a *App) GetAt(t *testing.T, at time.Time, path, cookie string) *Response {
	t.Helper()
	a.Sessions.Close()
	rec := httptest.NewRecorder()
	synctest.Test(t, func(*testing.T) {
		time.Sleep(time.Until(at))
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		a.Server.Config.Handler.ServeHTTP(rec, req)
	})
	return &Response{Method: http.MethodGet, Path: path, StatusCode: rec.Code, Header: rec.Header(), Body: rec.Body.Bytes()}
}

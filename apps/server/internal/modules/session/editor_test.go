package session_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/editor"
)

type editorRuntime struct {
	*fakeRuntime
	backendAddr string
	mu          sync.Mutex
	starts      int
	running     int
}

func (r *editorRuntime) ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(argv) == 2 && argv[1] == protocol.EditorCommand {
		r.mu.Lock()
		r.starts++
		r.running++
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.running--
			r.mu.Unlock()
		}()
		err := editor.Run(ctx, stdin, stdout, editor.Options{
			StartServer: func(ctx context.Context, req protocol.EditorRequest) (string, <-chan error, func(), error) {
				exited := make(chan error)
				return r.backendAddr, exited, func() {}, nil
			},
		})
		if err != nil {
			return 1, err
		}
		return 0, nil
	}
	return r.fakeRuntime.ExecSession(ctx, projectID, sessionID, argv, stdin, stdout, stderr)
}

func TestEditorOpenReuseAndIdleClose(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("editor-ok:" + r.URL.Path))
	}))
	defer backend.Close()

	rt := &editorRuntime{
		fakeRuntime: &fakeRuntime{script: ready},
		backendAddr: strings.TrimPrefix(backend.URL, "http://"),
	}
	m, _, projectID := setupWith(t, rt, func(o *session.Options) {
		o.EditorGrace = 150 * time.Millisecond
	})
	t.Cleanup(m.Close)
	s := settled(t, m, create(t, m, projectID).ID)

	basePath := "/web/editor/" + s.ID
	t1, err := m.OpenEditor(context.Background(), s.ID, basePath)
	if err != nil {
		t.Fatalf("OpenEditor: %v", err)
	}
	if t1.Token() == "" || t1.BasePath() != basePath {
		t.Fatalf("unexpected tunnel metadata: token=%q basePath=%q", t1.Token(), t1.BasePath())
	}

	// Second call reuses the same tunnel instead of starting another runner.
	t2, err := m.OpenEditor(context.Background(), s.ID, basePath)
	if err != nil {
		t.Fatalf("second OpenEditor: %v", err)
	}
	if t1 != t2 {
		t.Fatal("expected second OpenEditor to reuse live tunnel")
	}

	client := &http.Client{
		Transport: &http.Transport{
			DialContext:       t1.DialContext,
			DisableKeepAlives: true,
		},
	}
	resp, err := client.Get("http://editor.local" + basePath + "/ping")
	if err != nil {
		t.Fatalf("GET through editor tunnel: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "editor-ok:"+basePath+"/ping" {
		t.Fatalf("unexpected body: %q", body)
	}

	rt.mu.Lock()
	starts := rt.starts
	rt.mu.Unlock()
	if starts != 1 {
		t.Fatalf("expected 1 editor start, got %d", starts)
	}

	// Wait for idle grace to close the tunnel.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !t1.Alive() {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if t1.Alive() {
		t.Fatal("expected idle editor tunnel to close after grace period")
	}
}

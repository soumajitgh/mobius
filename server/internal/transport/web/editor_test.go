package web_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/server/internal/runtime/runner/editor"
)

type editorTestRunner struct {
	scriptedRunner
	backendAddr string
}

func (r editorTestRunner) ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(argv) == 2 && argv[1] == protocol.EditorCommand {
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
	return r.scriptedRunner.ExecSession(ctx, projectID, sessionID, argv, stdin, stdout, stderr)
}

func TestSessionEditorRedirectAndProxy(t *testing.T) {
	var gotPath, gotFolder, gotQueryToken, gotCookieToken string
	var leakedMobiusCookie bool
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotFolder = r.URL.Query().Get("folder")
		gotQueryToken = r.URL.Query().Get("tkn")
		if c, err := r.Cookie("vscode-tkn"); err == nil {
			gotCookieToken = c.Value
		}
		if _, err := r.Cookie("mobius_access"); err == nil {
			leakedMobiusCookie = true
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=60")
		_, _ = w.Write([]byte("<html>openvscode-workbench</html>"))
	}))
	defer backend.Close()

	f := newFixtureWithRuntime(t, editorTestRunner{backendAddr: strings.TrimPrefix(backend.URL, "http://")})
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	location := newSession(t, f, p.ID)
	sessionID := location[strings.LastIndex(location, "/")+1:]

	// Clicking Open Editor starts the sandbox editor and redirects to /web/editor/{session}/?folder=/workspace.
	launch := f.request(http.MethodGet, location+"/editor", f.first, nil, false)
	wantRedirect := "/web/editor/" + sessionID + "/?folder=%2Fworkspace"
	if launch.Code != http.StatusFound || launch.Header().Get("Location") != wantRedirect {
		t.Fatalf("GET /editor returned %d %q, want 302 %q", launch.Code, launch.Header().Get("Location"), wantRedirect)
	}

	// Following the redirect proxies to OpenVSCode Server with the connection
	// token injected via cookie (never ?tkn=, which triggers redirect loops)
	// and without leaking Mobius auth cookies into the sandbox.
	proxied := f.request(http.MethodGet, wantRedirect, f.first, nil, false)
	expect(t, proxied, http.StatusOK, "openvscode-workbench")
	if gotPath != "/web/editor/"+sessionID+"/" {
		t.Fatalf("backend path = %q, want %q", gotPath, "/web/editor/"+sessionID+"/")
	}
	if gotFolder != "/workspace" {
		t.Fatalf("backend folder = %q, want /workspace", gotFolder)
	}
	if gotQueryToken != "" {
		t.Fatalf("expected no ?tkn= query param (causes OpenVSCode redirect loop), got %q", gotQueryToken)
	}
	if gotCookieToken == "" {
		t.Fatal("expected server-side vscode-tkn cookie to be injected into proxied request")
	}
	if leakedMobiusCookie {
		t.Fatal("mobius_access cookie must not be forwarded to the sandbox editor")
	}
	if csp := proxied.Header().Get("Content-Security-Policy"); csp != "" {
		t.Fatalf("editor proxy should not apply dashboard CSP, got %q", csp)
	}
	if xfo := proxied.Header().Get("X-Frame-Options"); xfo != "SAMEORIGIN" {
		t.Fatalf("editor proxy X-Frame-Options = %q, want SAMEORIGIN", xfo)
	}

	// Missing trailing slash redirects to the workspace root URL.
	bare := f.request(http.MethodGet, "/web/editor/"+sessionID, f.first, nil, false)
	if bare.Code != http.StatusFound || bare.Header().Get("Location") != wantRedirect {
		t.Fatalf("GET /web/editor/%s returned %d %q, want 302 %q", sessionID, bare.Code, bare.Header().Get("Location"), wantRedirect)
	}

	// Cross-origin WebSocket upgrade is rejected.
	wsReq := httptest.NewRequest(http.MethodGet, "/web/editor/"+sessionID+"/", nil)
	wsReq.Host = "127.0.0.1"
	wsReq.Header.Set("Upgrade", "websocket")
	wsReq.Header.Set("Origin", "https://evil.example")
	wsReq.AddCookie(&http.Cookie{Name: "mobius_access", Value: f.first.token})
	wsRec := httptest.NewRecorder()
	f.router.ServeHTTP(wsRec, wsReq)
	if wsRec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin websocket upgrade returned %d, want 403", wsRec.Code)
	}

	// Non-existent session returns 404.
	expect(t, f.request(http.MethodGet, "/web/editor/missing123/", f.first, nil, false), http.StatusNotFound, "")
}

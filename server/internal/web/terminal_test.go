package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/soumajitgh/mobius/server/internal/project"
)

func TestSessionTerminal(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	location := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")
	page := location + "/terminal"
	shells := location + "/terminals"

	expect(t, f.request("GET", location, f.first, nil, false), 200, `<a href="`+page+`" class="session-tab">`)

	// The page loads xterm.js, and only it may add inline styles.
	w := f.request("GET", page, f.first, nil, false)
	expect(t, w, 200, `<a href="`+page+`" class="session-tab" aria-current="page">`)
	expect(t, w, 200, `data-terminal-url="`+shells+`" data-terminal-shells="[]" data-terminal-max="5"`)
	expect(t, w, 200, `<script src="/web/assets/xterm.js" defer>`)
	expect(t, w, 200, `<link rel="stylesheet" href="/web/assets/xterm.css">`)
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "style-src 'self' 'unsafe-inline'") || !strings.Contains(csp, "script-src 'self';") {
		t.Fatalf("terminal policy = %q", csp)
	}
	if csp := f.request("GET", location, f.first, nil, false).Header().Get("Content-Security-Policy"); strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("the chat page allows inline styles: %q", csp)
	}

	// Opening a shell answers with it, and the page lists it.
	w = f.request("POST", shells, f.first, nil, false)
	var shell struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Running bool   `json:"running"`
	}
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &shell) != nil || shell.Name != "Shell 1" || !shell.Running {
		t.Fatalf("open shell returned %d %s", w.Code, w.Body)
	}
	expect(t, f.request("GET", page, f.first, nil, false), 200, shell.ID)

	// The socket relays typing to the shell and its output back.
	server := httptest.NewServer(f.router)
	defer server.Close()
	dial := func(origin string) (*websocket.Conn, *http.Response, error) {
		header := http.Header{"Cookie": {"mobius_access=" + f.first.token}}
		if origin != "" {
			header.Set("Origin", origin)
		}
		return websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http")+shells+"/"+shell.ID+"/socket", &websocket.DialOptions{HTTPHeader: header})
	}
	conn, _, err := dial(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := conn.Write(t.Context(), websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(t.Context(), websocket.MessageBinary, []byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	read := func(c *websocket.Conn) (websocket.MessageType, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		kind, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return kind, string(data)
	}
	// The shell's name comes first, then its output.
	if kind, data := read(conn); kind != websocket.MessageText || data != `{"type":"title","title":"bash"}` {
		t.Fatalf("first message = %v %q", kind, data)
	}
	if kind, data := read(conn); kind != websocket.MessageBinary || data != "echo:ls\r" {
		t.Fatalf("shell output = %v %q", kind, data)
	}
	expect(t, f.request("GET", page, f.first, nil, false), 200, `&#34;title&#34;:&#34;bash&#34;`)

	// Another site cannot open the shell.
	if _, resp, err := dial("https://attacker.example"); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site socket = %v %v", resp, err)
	}

	// A second window takes the shell over and replays its output.
	second, _, err := dial("")
	if err != nil {
		t.Fatal(err)
	}
	defer second.CloseNow()
	if _, data := read(second); data != "echo:ls\r" {
		t.Fatalf("replay = %q", data)
	}
	if _, data := read(second); !strings.Contains(data, `"title":"bash"`) {
		t.Fatalf("title after replay = %q", data)
	}
	if kind, data := read(conn); kind != websocket.MessageText || !strings.Contains(data, `"reason":"replaced"`) {
		t.Fatalf("replaced window got %v %q", kind, data)
	}

	// Closing the shell ends its socket and forgets it.
	expect(t, f.request("POST", shells+"/"+shell.ID+"/close", f.first, nil, false), 204, "")
	if kind, data := read(second); kind != websocket.MessageText || !strings.Contains(data, `"reason":"closed"`) {
		t.Fatalf("closed shell sent %v %q", kind, data)
	}
	expect(t, f.request("POST", shells+"/"+shell.ID+"/close", f.first, nil, false), 404, "")
	if _, resp, err := dial(""); err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("socket to a closed shell = %v %v", resp, err)
	}

	// Shells are their owner's alone, and each session holds a few.
	expect(t, f.request("POST", "/web/projects/"+p.ID+"/sessions/missing123/terminals", f.first, nil, false), 404, "")
	for range 5 {
		expect(t, f.request("POST", shells, f.first, nil, false), 201, "")
	}
	expect(t, f.request("POST", shells, f.first, nil, false), 409, "at most 5 shells")
}

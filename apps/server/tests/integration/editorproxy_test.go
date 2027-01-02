package integration_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const editorCookie = "mobius_editor"

// editorHit is a request as the web editor in the sandbox received it.
type editorHit struct {
	method, uri, host, body string
	header                  http.Header
}

// editorEnv is an app whose sandboxes run a stub web editor. The stub reports
// every request on hits, echoes WebSocket messages and answers other requests
// with "editor".
type editorEnv struct {
	*harness.App
	owner   uuid.UUID
	profile llm.Profile
	authed  *harness.Client
	project projecthttp.Project
	editors *harness.EditorStub
	hits    chan editorHit
}

func newEditorEnv(t *testing.T, opts ...harness.Option) editorEnv {
	t.Helper()
	app := harness.New(t, opts...)
	owner, _, authed := app.BootstrapAndLogin(t)
	env := editorEnv{App: app, owner: owner.Id, profile: app.SeedLLMProfile(t, owner.Id), authed: authed, hits: make(chan editorHit, 32)}
	env.project = app.CreateProject(t, authed, "editor")
	env.editors = app.StubEditors(http.HandlerFunc(env.serveEditor))
	return env
}

func (e editorEnv) serveEditor(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	e.hits <- editorHit{method: r.Method, uri: r.RequestURI, host: r.Host, body: string(body), header: r.Header}
	switch {
	case r.Header.Get("Upgrade") != "":
		// The proxy is what has to check origins.
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			typ, msg, err := conn.Read(r.Context())
			if err != nil || conn.Write(r.Context(), typ, append([]byte("echo "), msg...)) != nil {
				return
			}
		}
	case strings.HasSuffix(r.URL.Path, "/abort"):
		panic(http.ErrAbortHandler)
	case r.Method == http.MethodPut:
		w.Header().Set("Cache-Control", "max-age=60")
		w.Header().Set("X-Editor", "stub")
		http.SetCookie(w, &http.Cookie{Name: "theme", Value: "dark"})
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "short and stout")
	default:
		_, _ = io.WriteString(w, "editor")
	}
}

func (e editorEnv) createSession(t *testing.T) sessionhttp.Session {
	t.Helper()
	return e.CreateSession(t, e.authed, sessionhttp.CreateSessionInput{ProjectId: e.project.Id})
}

// launch asks the API for a launch URL.
func (e editorEnv) launch(t *testing.T, sessionID string) string {
	t.Helper()
	return harness.Decode[sessionhttp.SessionEditorLaunch](t,
		e.authed.Post(t, sessionsPath+"/"+sessionID+"/editor", nil), http.StatusOK).Url
}

// open launches the editor and returns the Cookie header that gives access to it.
func (e editorEnv) open(t *testing.T, sessionID string) string {
	t.Helper()
	resp := e.visit(t, e.launch(t, sessionID), "").ExpectStatus(t, http.StatusFound)
	return editorCookie + "=" + responseCookie(t, resp).Value
}

// visit sends a GET request with a Cookie header and follows no redirects.
func (e editorEnv) visit(t *testing.T, path, cookie string) *harness.Response {
	t.Helper()
	return e.Client().WithoutRedirects().WithHeader("Cookie", cookie).Get(t, path)
}

func (e editorEnv) dial(t *testing.T, sessionID, cookie string) *harness.WSConn {
	t.Helper()
	ws := e.MustDialWS(t, editorPath(sessionID)+"/socket", http.Header{"Cookie": {cookie}})
	harness.Receive(t, "the WebSocket request", e.hits)
	return ws
}

// expectUntouched checks that no request reached an editor.
func (e editorEnv) expectUntouched(t *testing.T) {
	t.Helper()
	select {
	case hit := <-e.hits:
		t.Fatalf("%s %s reached the editor", hit.method, hit.uri)
	default:
	}
}

func editorPath(sessionID string) string { return "/editor/" + sessionID }

func responseCookie(t *testing.T, resp *harness.Response) *http.Cookie {
	t.Helper()
	cookies := (&http.Response{Header: resp.Header}).Cookies()
	if len(cookies) != 1 {
		t.Fatalf("%s set cookies %v, want one", resp.Path, cookies)
	}
	return cookies[0]
}

// echo sends a message on ws and checks that the editor answers it.
func echo(t *testing.T, ws *harness.WSConn, typ websocket.MessageType, msg string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), harness.WaitTimeout)
	defer cancel()
	if err := ws.Conn.Write(ctx, typ, []byte(msg)); err != nil {
		t.Fatalf("write to the editor: %v", err)
	}
	gotType, got, err := ws.Conn.Read(ctx)
	if err != nil || gotType != typ || string(got) != "echo "+msg {
		t.Fatalf("editor answered %v %q, %v, want %v %q", gotType, got, err, typ, "echo "+msg)
	}
}

func TestEditorLaunchStartsOneEditor(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	s := env.createSession(t)
	// The other launches arrive while the first one still starts the editor.
	env.editors.DelayStarts(200 * time.Millisecond)
	request := func() *harness.Response { return env.authed.Post(t, sessionsPath+"/"+s.Id+"/editor", nil) }
	urls := map[string]bool{}
	for _, resp := range harness.Concurrently(t, request, request, request, request) {
		launchURL := harness.Decode[sessionhttp.SessionEditorLaunch](t, resp, http.StatusOK).Url
		if ticket, ok := strings.CutPrefix(launchURL, editorPath(s.Id)+"?ticket="); !ok || len(ticket) < 32 {
			t.Fatalf("launch URL = %q", launchURL)
		}
		urls[launchURL] = true
	}
	starts := env.editors.Starts()
	if len(urls) != 4 || len(starts) != 1 {
		t.Fatalf("four launches returned %d URLs and started %d editors, want 4 and 1", len(urls), len(starts))
	}

	// The editor's terminals use the session's model and key.
	start := starts[0]
	if start.BasePath != editorPath(s.Id) || len(start.Token) < 32 || start.Env == nil {
		t.Fatalf("editor request = base path %q, token length %d, env %v", start.BasePath, len(start.Token), start.Env != nil)
	}
	if start.Env.Provider != "anthropic" || start.Env.Model != env.profile.Model || start.Env.Key != "sk-ant-integration-test-key" {
		t.Fatalf("editor environment = provider %q, model %q", start.Env.Provider, start.Env.Model)
	}
	for launchURL := range urls {
		if strings.Contains(launchURL, start.Token) {
			t.Fatal("the launch URL contains the editor's own token")
		}
		env.visit(t, launchURL, "").ExpectStatus(t, http.StatusFound)
	}
}

func TestEditorLaunchNeedsReadySession(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	launch := func(id string) *harness.Response { return env.authed.Post(t, sessionsPath+"/"+id+"/editor", nil) }
	launch("abcdefghijkl").ExpectProblem(t, http.StatusNotFound, "not_found")

	env.Runner.SetScript(func(context.Context, protocol.StartRequest, *json.Encoder) (int, error) { return 1, nil })
	failed := env.createSession(t)
	launch(failed.Id).ExpectProblem(t, http.StatusServiceUnavailable, "session_not_ready")

	env.Runner.SetScript(nil)
	held, release := env.Runner.HoldStarts(t)
	starting := harness.Decode[sessionhttp.Session](t,
		env.authed.Post(t, sessionsPath, sessionhttp.CreateSessionInput{ProjectId: env.project.Id}), http.StatusCreated)
	harness.Receive(t, "the host to start", held)
	launch(starting.Id).ExpectProblem(t, http.StatusServiceUnavailable, "session_not_ready")
	release()
	env.WaitSessionSettled(t, starting.Id)

	env.Client().Post(t, sessionsPath+"/"+starting.Id+"/editor", nil).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	if n := len(env.editors.Starts()); n != 0 {
		t.Fatalf("refused launches started %d editors", n)
	}
	launch(starting.Id).ExpectStatus(t, http.StatusOK)
}

func TestEditorHandshakeSetsScopedCookie(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	s := env.createSession(t)
	workspace := editorPath(s.Id) + "/?folder=" + url.QueryEscape(protocol.WorkspaceRoot)

	launchURL := env.launch(t, s.Id)
	resp := env.visit(t, launchURL, "").ExpectStatus(t, http.StatusFound).
		ExpectHeader(t, "Location", workspace).
		ExpectHeader(t, "Referrer-Policy", "same-origin").
		ExpectHeader(t, "X-Frame-Options", "SAMEORIGIN")
	c := responseCookie(t, resp)
	if c.Name != editorCookie || c.Path != editorPath(s.Id) || c.Domain != "" || !c.HttpOnly || c.Secure ||
		c.SameSite != http.SameSiteLaxMode || c.MaxAge != int((12*time.Hour).Seconds()) {
		t.Fatalf("cookie = %+v", c)
	}
	if _, ticket, _ := strings.Cut(launchURL, "ticket="); len(c.Value) < 32 || c.Value == ticket {
		t.Fatal("the cookie is not a new secret")
	}
	// Opening the bare path again, as from a bookmark, leads to the workspace.
	env.visit(t, editorPath(s.Id), c.Name+"="+c.Value).ExpectStatus(t, http.StatusFound).ExpectHeader(t, "Location", workspace)
	env.expectUntouched(t)

	// A browser that follows the launch URL lands in the editor and stays signed in.
	browser := env.Client().WithCookieJar(t)
	launchURL = env.launch(t, s.Id)
	if got := browser.Get(t, launchURL).ExpectStatus(t, http.StatusOK); string(got.Body) != "editor" {
		t.Fatalf("body = %s", got.Body)
	}
	if hit := harness.Receive(t, "the workspace request", env.hits); hit.uri != workspace {
		t.Fatalf("editor received %s, want %s", hit.uri, workspace)
	}
	browser.Get(t, editorPath(s.Id)+"/app.js").ExpectStatus(t, http.StatusOK)

	// A ticket works once, even when several requests race for it.
	env.visit(t, launchURL, "").ExpectStatus(t, http.StatusUnauthorized)
	launchURL = env.launch(t, s.Id)
	redeem := func() *harness.Response { return env.visit(t, launchURL, "") }
	var statuses []int
	for _, r := range harness.Concurrently(t, redeem, redeem, redeem, redeem) {
		statuses = append(statuses, r.StatusCode)
	}
	slices.Sort(statuses)
	if want := []int{http.StatusFound, 401, 401, 401}; !slices.Equal(statuses, want) {
		t.Fatalf("racing requests got %v, want %v", statuses, want)
	}
}

func TestEditorRejectsInvalidCredentials(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	s := env.createSession(t)
	path := editorPath(s.Id)
	cookie := env.open(t, s.Id)
	_, grant, _ := strings.Cut(cookie, "=")
	launchURL := env.launch(t, s.Id)
	_, ticket, _ := strings.Cut(launchURL, "ticket=")
	tamper := func(secret string) string {
		first := "A"
		if secret[0] == 'A' {
			first = "B"
		}
		return first + secret[1:]
	}

	for _, tc := range []struct {
		name, path, cookie string
		status             int
	}{
		{"nothing", path + "/", "", http.StatusUnauthorized},
		{"nothing on the bare path", path, "", http.StatusUnauthorized},
		{"empty ticket", path + "?ticket=", "", http.StatusUnauthorized},
		{"tampered ticket", path + "?ticket=" + tamper(ticket), "", http.StatusUnauthorized},
		{"tampered ticket with a valid cookie", path + "?ticket=" + tamper(ticket), cookie, http.StatusUnauthorized},
		{"ticket below the launch path", path + "/?ticket=" + ticket, "", http.StatusUnauthorized},
		{"empty cookie", path + "/", editorCookie + "=", http.StatusUnauthorized},
		{"tampered cookie", path + "/", editorCookie + "=" + tamper(grant), http.StatusUnauthorized},
		{"cookie with another name", path + "/", "other=" + grant, http.StatusUnauthorized},
		{"ticket as cookie", path + "/", editorCookie + "=" + ticket, http.StatusUnauthorized},
		{"cookie as ticket", path + "?ticket=" + grant, "", http.StatusUnauthorized},
		{"malformed session", "/editor/Not-An-ID/", cookie, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := env.visit(t, tc.path, tc.cookie).ExpectStatus(t, tc.status)
			if got := resp.Header.Get("Set-Cookie"); got != "" {
				t.Fatalf("refused request set cookie %q", got)
			}
		})
	}
	env.expectUntouched(t)

	// The cookie opens the editor only, not the API.
	env.visit(t, sessionsPath+"/"+s.Id, cookie).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	// None of the attempts used up the real credentials.
	env.visit(t, launchURL, "").ExpectStatus(t, http.StatusFound)
	env.visit(t, path+"/", cookie).ExpectStatus(t, http.StatusOK)
}

func TestEditorKeepsSessionsApart(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	first, second := env.createSession(t), env.createSession(t)
	firstCookie, secondCookie := env.open(t, first.Id), env.open(t, second.Id)

	// Each cookie leads to the editor of its own session only.
	env.visit(t, editorPath(second.Id)+"/", firstCookie).ExpectStatus(t, http.StatusUnauthorized)
	env.visit(t, editorPath(second.Id), firstCookie).ExpectStatus(t, http.StatusUnauthorized)
	_, resp, err := env.DialWS(t, editorPath(second.Id)+"/socket", http.Header{"Cookie": {firstCookie}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("WebSocket with another session's cookie: %v, %v, want 401", resp, err)
	}
	env.expectUntouched(t)
	starts := env.editors.Starts()
	if len(starts) != 2 || starts[0].Token == starts[1].Token {
		t.Fatalf("started %d editors, want two with different tokens", len(starts))
	}
	for i, tc := range []struct{ id, cookie string }{{first.Id, firstCookie}, {second.Id, secondCookie}} {
		env.visit(t, editorPath(tc.id)+"/", tc.cookie).ExpectStatus(t, http.StatusOK)
		if hit := harness.Receive(t, "the request", env.hits); hit.header.Get("Cookie") != "vscode-tkn="+starts[i].Token {
			t.Fatalf("session %d was proxied to another session's editor", i)
		}
	}

	// A ticket tried on another session is refused.
	_, ticket, _ := strings.Cut(env.launch(t, first.Id), "ticket=")
	resp = env.visit(t, editorPath(second.Id)+"?ticket="+ticket, "").ExpectStatus(t, http.StatusUnauthorized)
	if got := resp.Header.Get("Set-Cookie"); got != "" {
		t.Fatalf("refused ticket set cookie %q", got)
	}

	// Credentials issued to one account do not work once the session is another's.
	launchURL := env.launch(t, second.Id)
	if err := env.DB.Exec(`UPDATE project_sessions SET owner_id = ? WHERE id = ?`, env.SeedOtherUser(t).String(), second.Id).Error; err != nil {
		t.Fatalf("give the session away: %v", err)
	}
	env.authed.Post(t, sessionsPath+"/"+second.Id+"/editor", nil).ExpectProblem(t, http.StatusNotFound, "not_found")
	env.visit(t, launchURL, "").ExpectStatus(t, http.StatusNotFound)
	env.visit(t, editorPath(second.Id)+"/", secondCookie).ExpectStatus(t, http.StatusNotFound)
	env.expectUntouched(t)
}

func TestEditorCredentialsExpire(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	s := env.createSession(t)
	before := time.Now()
	cookie := env.open(t, s.Id)
	fresh, stale := env.launch(t, s.Id), env.launch(t, s.Id)
	after := time.Now()

	env.GetAt(t, before.Add(59*time.Second), fresh, "").ExpectStatus(t, http.StatusFound)
	env.GetAt(t, after.Add(61*time.Second), stale, "").ExpectStatus(t, http.StatusUnauthorized)

	env.GetAt(t, before.Add(12*time.Hour-time.Second), editorPath(s.Id), cookie).ExpectStatus(t, http.StatusFound)
	env.GetAt(t, after.Add(12*time.Hour+time.Second), editorPath(s.Id), cookie).ExpectStatus(t, http.StatusUnauthorized)
}

func TestEditorProxiesHTTP(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	s := env.createSession(t)
	cookie := env.open(t, s.Id)
	uri := editorPath(s.Id) + "/files/a%2Fb%20c?x=1&y=%26&x=2"
	resp := env.Client().WithHeaders(map[string]string{
		"Cookie":            cookie + "; theme=light; vscode-tkn=from-the-browser",
		"X-Custom":          "kept",
		"X-Forwarded-Proto": "https",
		"X-Forwarded-Host":  "evil.example.com",
	}).DoRaw(t, http.MethodPut, uri, "text/plain", strings.NewReader("new content"))

	resp.ExpectStatus(t, http.StatusTeapot).
		ExpectHeader(t, "Cache-Control", "max-age=60").
		ExpectHeader(t, "X-Editor", "stub").
		ExpectHeader(t, "Set-Cookie", "theme=dark").
		ExpectHeader(t, "Referrer-Policy", "same-origin").
		ExpectHeader(t, "X-Frame-Options", "SAMEORIGIN")
	if string(resp.Body) != "short and stout" {
		t.Fatalf("body = %s", resp.Body)
	}

	hit := harness.Receive(t, "the proxied request", env.hits)
	host := strings.TrimPrefix(env.Server.URL, "http://")
	if hit.method != http.MethodPut || hit.uri != uri || hit.host != host || hit.body != "new content" {
		t.Fatalf("editor received %s %s for %s with body %q", hit.method, hit.uri, hit.host, hit.body)
	}
	for key, want := range map[string]string{
		"Content-Type": "text/plain", "X-Custom": "kept", "X-Forwarded-Proto": "http", "X-Forwarded-Host": host,
		// The cookie that opens the proxy stays out of the sandbox, and the editor's own token replaces the browser's.
		"Cookie": "theme=light; vscode-tkn=" + env.editors.Starts()[0].Token,
	} {
		if got := hit.header.Values(key); !slices.Equal(got, []string{want}) {
			t.Errorf("header %s = %q, want %q", key, got, want)
		}
	}
}

func TestEditorProxiesWebSocket(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	s := env.createSession(t)
	cookie := env.open(t, s.Id)
	uri := editorPath(s.Id) + "/socket?reconnect=1"
	ws := env.MustDialWS(t, uri, http.Header{"Cookie": {cookie}, "Origin": {env.Server.URL}})
	hit := harness.Receive(t, "the WebSocket request", env.hits)
	if hit.uri != uri || hit.header.Get("Cookie") != "vscode-tkn="+env.editors.Starts()[0].Token {
		t.Fatalf("editor received %s with cookies %q", hit.uri, hit.header.Get("Cookie"))
	}

	echo(t, ws, websocket.MessageText, "hello")
	echo(t, ws, websocket.MessageBinary, "\x00\xff")
	// Other requests share the tunnel with the open socket.
	env.visit(t, editorPath(s.Id)+"/", cookie).ExpectStatus(t, http.StatusOK)
	echo(t, ws, websocket.MessageText, "still here")
	if n := len(env.editors.Starts()); n != 1 {
		t.Fatalf("started %d editors, want 1", n)
	}
}

func TestEditorWebSocketChecksOrigin(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t, harness.WithCORSOrigins("https://app.example.com"))
	s := env.createSession(t)
	cookie := env.open(t, s.Id)
	path := editorPath(s.Id) + "/socket"
	host := strings.TrimPrefix(env.Server.URL, "http://")

	// Even origins that may call the API get no access to the editor.
	for _, origin := range []string{
		"https://evil.example.com", "https://app.example.com", "http://localhost:5173", "https://" + host, "http://" + host + ".evil.example.com", "null",
	} {
		_, resp, err := env.DialWS(t, path, http.Header{"Cookie": {cookie}, "Origin": {origin}})
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("WebSocket from %s: %v, %v, want 403", origin, resp, err)
		}
	}
	if _, resp, err := env.DialWS(t, path, http.Header{"Origin": {env.Server.URL}}); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("WebSocket without a cookie: %v, %v, want 401", resp, err)
	}
	env.expectUntouched(t)
	// Clients that are not browsers send no origin.
	echo(t, env.dial(t, s.Id, cookie), websocket.MessageText, "hello")
}

func TestEditorBehindHTTPSProxy(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t, harness.WithTrustedProxy("127.0.0.0/8"))
	s := env.createSession(t)
	https := env.Client().WithoutRedirects().WithHeader("X-Forwarded-Proto", "https")
	c := responseCookie(t, https.Get(t, env.launch(t, s.Id)).ExpectStatus(t, http.StatusFound))
	if !c.Secure || !c.HttpOnly {
		t.Fatalf("cookie = %+v, want it secure", c)
	}
	cookie := c.Name + "=" + c.Value
	https.WithHeader("Cookie", cookie).Get(t, editorPath(s.Id)+"/").ExpectStatus(t, http.StatusOK)
	if hit := harness.Receive(t, "the proxied request", env.hits); hit.header.Get("X-Forwarded-Proto") != "https" {
		t.Fatalf("X-Forwarded-Proto = %q, want https", hit.header.Get("X-Forwarded-Proto"))
	}

	headers := http.Header{"Cookie": {cookie}, "X-Forwarded-Proto": {"https"}, "Origin": {env.Server.URL}}
	if _, resp, err := env.DialWS(t, editorPath(s.Id)+"/socket", headers); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("WebSocket from the http origin: %v, %v, want 403", resp, err)
	}
	headers.Set("Origin", strings.Replace(env.Server.URL, "http://", "https://", 1))
	echo(t, env.MustDialWS(t, editorPath(s.Id)+"/socket", headers), websocket.MessageText, "hello")
}

func TestEditorStopsWithSession(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	s := env.createSession(t)
	path := sessionsPath + "/" + s.Id
	ws := env.dial(t, s.Id, env.open(t, s.Id))
	stopped := func() {
		t.Helper()
		ws.ExpectClose(t, harness.WaitTimeout)
		harness.Eventually(t, "the editor to stop", func() bool { return !env.editors.Running(s.Id) })
	}

	env.authed.Delete(t, path+"/runtime").ExpectStatus(t, http.StatusNoContent)
	stopped()

	// While the session starts again, neither credential opens the editor.
	cookie, launchURL := env.open(t, s.Id), env.launch(t, s.Id)
	env.authed.Delete(t, path+"/runtime").ExpectStatus(t, http.StatusNoContent)
	starts := len(env.editors.Starts())
	held, release := env.Runner.HoldStarts(t)
	env.authed.Put(t, path+"/runtime", nil).ExpectStatus(t, http.StatusAccepted)
	harness.Receive(t, "the host to start", held)
	env.visit(t, launchURL, "").ExpectStatus(t, http.StatusConflict)
	env.visit(t, editorPath(s.Id)+"/", cookie).ExpectStatus(t, http.StatusConflict)
	env.expectUntouched(t)
	if n := len(env.editors.Starts()); n != starts {
		t.Fatalf("started %d editors for a session that is not ready", n-starts)
	}
	release()
	env.WaitSessionSettled(t, s.Id)
	ws = env.dial(t, s.Id, cookie)
	echo(t, ws, websocket.MessageText, "back")

	// Deleting the session ends its editor and every credential.
	launchURL = env.launch(t, s.Id)
	env.authed.Delete(t, path).ExpectStatus(t, http.StatusNoContent)
	stopped()
	env.authed.Post(t, path+"/editor", nil).ExpectProblem(t, http.StatusNotFound, "not_found")
	env.visit(t, launchURL, "").ExpectStatus(t, http.StatusNotFound)
	env.visit(t, editorPath(s.Id)+"/", cookie).ExpectStatus(t, http.StatusNotFound)
	env.expectUntouched(t)
}

func TestEditorRestartsWithNewProfile(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	other := llm.Profile{ID: "other-model", Name: "Other", ConnectionID: env.profile.ConnectionID, Model: "other-model"}
	env.LLMValidator.SetValidateFunc(func(context.Context, string, string) ([]string, error) {
		return []string{env.profile.Model, other.Model}, nil
	})
	if err := env.LLM.SaveProfile(t.Context(), env.owner, other); err != nil {
		t.Fatalf("save profile: %v", err)
	}
	s := env.createSession(t)
	cookie := env.open(t, s.Id)
	ws := env.dial(t, s.Id, cookie)

	// Terminals in the old editor would keep using the old model.
	env.authed.Patch(t, sessionsPath+"/"+s.Id, map[string]any{"profile_id": other.ID}).ExpectStatus(t, http.StatusOK)
	ws.ExpectClose(t, harness.WaitTimeout)
	env.visit(t, editorPath(s.Id)+"/", cookie).ExpectStatus(t, http.StatusOK)
	starts := env.editors.Starts()
	if len(starts) != 2 || starts[0].Env.Model != env.profile.Model || starts[1].Env.Model != other.Model {
		t.Fatalf("started %d editors, the last with model %q, want 2 and %q", len(starts), starts[len(starts)-1].Env.Model, other.Model)
	}
}

func TestEditorFailuresAreTemporary(t *testing.T) {
	t.Parallel()

	env := newEditorEnv(t)
	s := env.createSession(t)
	launch := sessionsPath + "/" + s.Id + "/editor"
	page := editorPath(s.Id) + "/"

	env.editors.FailStarts("no space left in /tmp/mobius-editor")
	resp := env.authed.Post(t, launch, nil)
	resp.ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	if strings.Contains(string(resp.Body), "mobius-editor") {
		t.Fatalf("the response exposes sandbox details: %s", resp.Body)
	}
	env.editors.FailStarts("")
	cookie := env.open(t, s.Id)
	ws := env.dial(t, s.Id, cookie)

	// The editor drops one request but keeps running.
	env.visit(t, page+"abort", cookie).ExpectStatus(t, http.StatusBadGateway)
	echo(t, ws, websocket.MessageText, "still here")

	// The editor crashes and cannot start again.
	env.editors.FailStarts("no space left in /tmp/mobius-editor")
	env.editors.Crash(t, s.Id)
	ws.ExpectClose(t, harness.WaitTimeout)
	if resp := env.visit(t, page, cookie).ExpectStatus(t, http.StatusServiceUnavailable); strings.Contains(string(resp.Body), "mobius-editor") {
		t.Fatalf("the response exposes sandbox details: %s", resp.Body)
	}

	// The same cookie works again once an editor starts.
	env.editors.FailStarts("")
	env.visit(t, page, cookie).ExpectStatus(t, http.StatusOK)
	starts := env.editors.Starts()
	if first, last := starts[1], starts[len(starts)-1]; len(starts) != 4 || first.Token == last.Token {
		t.Fatalf("started %d editors, want 4 with new tokens", len(starts))
	}

	// Without the database the proxy cannot check who owns the session.
	env.BreakTable(t, "project_sessions")
	env.visit(t, page, cookie).ExpectStatus(t, http.StatusServiceUnavailable)
}

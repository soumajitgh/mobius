package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/metrics"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
)

// scriptedRunner reports every session as started.
type scriptedRunner struct{}

func (scriptedRunner) EnsureSessionRunning(_ context.Context, _, _ string) error { return nil }
func (scriptedRunner) StopSession(_ context.Context, _, _ string) error          { return nil }
func (scriptedRunner) RemoveSession(_ context.Context, _, _ string) error        { return nil }

// scriptedChanges is what every session's workspace reports as changed.
const scriptedChanges = "main\n" +
	"diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1,2 +1,2 @@ Demo\n # Demo\n-old </script>\n+new </script>\n" +
	"diff --git a/go.sum b/go.sum\n--- a/go.sum\n+++ b/go.sum\n@@ -1 +1,2 @@\n a v1\n+b v1\n" +
	"diff --git a/src/app.go b/src/app.go\nnew file mode 100644\n--- /dev/null\n+++ b/src/app.go\n@@ -0,0 +1,2 @@\n+package src\n+\n"

func (scriptedRunner) ExecSession(_ context.Context, _, _ string, argv []string, stdin io.Reader, stdout, _ io.Writer) (int, error) {
	if len(argv) == 2 && argv[1] == protocol.TerminalCommand {
		// An echo shell: it prints what it is sent until its input closes.
		if err := protocol.WriteTerminalFrame(stdout, protocol.TerminalTitle, []byte("bash")); err != nil {
			return 0, err
		}
		for {
			kind, payload, err := protocol.ReadTerminalFrame(stdin)
			if err != nil {
				return 0, nil
			}
			if kind == protocol.TerminalInput {
				if err := protocol.WriteTerminalFrame(stdout, protocol.TerminalOutput, append([]byte("echo:"), payload...)); err != nil {
					return 0, err
				}
			}
		}
	}
	if len(argv) == 3 && argv[0] == "bash" && strings.Contains(argv[2], "git diff --cached") {
		_, err := io.WriteString(stdout, scriptedChanges)
		return 0, err
	}
	if len(argv) < 2 || argv[1] != protocol.HostCommand {
		return 0, nil
	}
	var req protocol.StartRequest
	line, _ := bufio.NewReader(stdin).ReadBytes('\n')
	if err := json.Unmarshal(line, &req); err != nil {
		return 1, nil
	}
	return 0, json.NewEncoder(stdout).Encode(protocol.Event{
		Type: protocol.EventReady, Workspace: protocol.WorkspaceRoot, Branch: protocol.Branch(req.Session),
		Harness: "OpenCode 2.4.5", HarnessSession: "ses_test",
	})
}

type fixedProfile struct{}

func (fixedProfile) ResolveProfile(_ context.Context, _ uuid.UUID, id string) (llm.ResolvedProfile, error) {
	return llm.ResolvedProfile{
		Profile:    llm.Profile{ID: id, Name: "Builder", ConnectionID: "openai-main", Model: "gpt-5"},
		Connection: llm.Connection{Metadata: llm.ConnectionMetadata{Provider: "openai", AuthType: llm.AuthAPIKey}, APIKey: "example-valid-key"},
	}, nil
}

func TestAdminSessions(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	projectPath := "/web/projects/" + p.ID
	newSession := projectPath + "/sessions"

	// Every project can start sessions straight away.
	page := f.request("GET", "/web/", f.first, nil, false)
	expect(t, page, 200, `<form method="post" action="`+newSession+`">`)
	expect(t, page, 200, `aria-label="New session in demo"`)

	// The sidebar button posts no profile: the first usable profile is used.
	w := f.request("POST", newSession, f.first, nil, false)
	location := w.Header().Get("Location")
	if w.Code != 303 || !strings.HasPrefix(location, newSession+"/") {
		t.Fatalf("create session returned %d %q", w.Code, location)
	}
	id := strings.TrimPrefix(location, newSession+"/")
	ready := f.waitFor(t, location+"/status", "Session ready")
	expect(t, ready, 200, "OpenCode 2.4.5")
	if strings.Contains(ready.Body.String(), "hx-trigger") {
		t.Fatal("a ready session still polls")
	}
	// The start page's poll reloads the page once the start ends.
	if w := f.request("GET", location+"/status", f.first, nil, true); w.Header().Get("HX-Refresh") != "true" {
		t.Fatal("the status poll did not reload a ready session's page")
	}
	page = f.request("GET", location, f.first, nil, false)
	expect(t, page, 200, "mobius/session/"+id)
	expect(t, page, 200, "Builder · gpt-5")
	expect(t, page, 200, `x-data="sessionChat"`)
	expect(t, page, 200, `data-stream="`+location+`/stream"`)
	expect(t, page, 200, "Ask the agent to work on this project")
	// The sidebar marks the current session and its sandbox's lifecycle, and
	// offers a menu that deletes it.
	expect(t, page, 200, `href="`+location+`" class="admin-nav-session" aria-current="page">`)
	expect(t, page, 200, `class="admin-nav-session-dot" data-status="`)
	expect(t, page, 200, `<span class="min-w-0 flex-1 truncate">New session</span>`)
	expect(t, page, 200, `popovertarget="session-menu-`+id+`"`)
	expect(t, page, 200, `<form method="post" action="`+location+`/delete" data-confirm=`)
	expect(t, page, 200, `<input type="hidden" name="return" value="`+location+`">`)

	// The old address redirects, and another project's path does not find it.
	if w := f.request("GET", "/web/sessions/"+id, f.first, nil, false); w.Code != 301 || w.Header().Get("Location") != location {
		t.Fatalf("old session address returned %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, f.request("GET", "/web/projects/"+nanoid.New()+"/sessions/"+id, f.first, nil, false), 404, "")
	expect(t, f.request("POST", newSession, f.first, url.Values{"profile": {"other"}}, false), 303, "")

	expect(t, f.request("POST", location+"/start", f.first, nil, false), 303, "")
	f.waitFor(t, location+"/status", "Session ready")

	expect(t, f.request("GET", newSession+"/"+nanoid.New(), f.first, nil, false), 404, "")

	// Deleting from another page returns there; deleting from the session's
	// own page lands on the dashboard.
	second := f.request("POST", newSession, f.first, nil, false).Header().Get("Location")
	f.waitFor(t, second+"/status", "Session ready")
	w = f.request("POST", second+"/delete", f.first, url.Values{"return": {location}}, false)
	if w.Code != 303 || w.Header().Get("Location") != location {
		t.Fatalf("delete returned %d %q", w.Code, w.Header().Get("Location"))
	}
	w = f.request("POST", location+"/delete", f.first, url.Values{"return": {location}}, false)
	if w.Code != 303 || w.Header().Get("Location") != "/web/" {
		t.Fatalf("delete returned %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, f.request("GET", location, f.first, nil, false), 404, "")
}

func TestAdminSidebarFoldsSessions(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "empty"})
	if err != nil {
		t.Fatal(err)
	}
	location := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")

	get := func(path, folded string) string {
		r := httptest.NewRequest("GET", "http://127.0.0.1"+path, nil)
		r.AddCookie(&http.Cookie{Name: "mobius_access", Value: f.first.token})
		if folded != "" {
			r.AddCookie(&http.Cookie{Name: "mobius_nav_folded", Value: folded})
		}
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("GET %s returned %d", path, w.Code)
		}
		return w.Body.String()
	}
	list := `<ul id="nav-sessions-` + p.ID + `" class="admin-nav-sessions" aria-label="demo sessions"`

	// The project name toggles its sessions; a project without any has no toggle.
	body := get("/web/", "")
	if !strings.Contains(body, `aria-expanded="true" aria-controls="nav-sessions-`+p.ID+`" data-fold="`+p.ID+`"`) || !strings.Contains(body, list+">") {
		t.Fatal("the sidebar did not render the project's sessions open with a fold toggle")
	}
	if strings.Contains(body, `data-fold="`+empty.ID+`"`) || strings.Contains(body, "admin-nav-row-label\"><svg") {
		t.Fatal("the sidebar offered a fold toggle without sessions, or kept the folder icon")
	}

	// The cookie folds it away, ignoring values that are not project IDs.
	body = get("/web/", "junk."+p.ID)
	if !strings.Contains(body, `aria-expanded="false"`) || !strings.Contains(body, list+" hidden>") {
		t.Fatal("the sidebar did not fold the project named in the cookie")
	}
	// The project holding the current session stays open.
	if body := get(location, p.ID); !strings.Contains(body, list+">") {
		t.Fatal("the sidebar folded the current session's project")
	}
}

// sessionMonitor serves canned samples for each session's sandbox.
type sessionMonitor struct {
	sessions map[string]metrics.SessionSeries
	touched  int
	after    int64
}

func (m *sessionMonitor) Latest() metrics.Snapshot                  { return metrics.Snapshot{} }
func (m *sessionMonitor) Query(metrics.Range, int64) metrics.Series { return metrics.Series{} }
func (m *sessionMonitor) Touch()                                    { m.touched++ }
func (m *sessionMonitor) Session(id string, _ time.Duration, after int64) metrics.SessionSeries {
	m.after = after
	return m.sessions[id]
}

func TestSessionHeaderMetrics(t *testing.T) {
	monitor := &sessionMonitor{sessions: map[string]metrics.SessionSeries{}}
	f := newMonitoredFixture(t, nil, withProjects, monitor)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	location := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")
	id := location[strings.LastIndex(location, "/")+1:]

	// One header: the graphs and details sit in the page's top row, with no
	// rail beside the conversation and no keyboard hint under the composer.
	page := f.request("GET", location, f.first, nil, false)
	expect(t, page, 200, `data-metrics-url="`+location+`/metrics"`)
	body := page.Body.String()
	for _, gone := range []string{"admin-aside", "session-rail", "session-header", "Enter sends", "Details"} {
		if strings.Contains(body, gone) {
			t.Errorf("session page still renders %q", gone)
		}
	}
	if !strings.Contains(body, `<div class="admin-header-actions"><div class="session-metrics"`) {
		t.Error("the graphs are not in the page header")
	}
	// A three-dot menu in the header holds the session's actions.
	for _, want := range []string{
		`popovertarget="session-menu"`,
		`<form method="post" action="` + location + `/start"><button type="submit" class="admin-nav-menu-item" role="menuitem">`,
		`<form method="post" action="` + location + `/delete" data-confirm=`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("session page is missing %q", want)
		}
	}

	v := func(f float64) *float64 { return &f }
	monitor.sessions[id] = metrics.SessionSeries{
		Now: time.UnixMilli(5000),
		Table: metrics.Table{Times: []int64{1000, 3000}, Avg: map[string][]*float64{
			metrics.SandboxCPU(id): {nil, v(12.345)},
			metrics.SandboxMem(id): {v(100), v(200)},
		}},
		MemLimit: 4 << 30, CPULimit: 2,
	}
	w := f.request("GET", location+"/metrics?after=1000", f.first, nil, false)
	var got struct {
		Now      int64      `json:"now"`
		T        []int64    `json:"t"`
		CPU      []*float64 `json:"cpu"`
		Mem      []*float64 `json:"mem"`
		MemLimit uint64     `json:"memLimit"`
		CPULimit float64    `json:"cpuLimit"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("metrics returned %d %s", w.Code, w.Body)
	}
	if got.Now != 5000 || len(got.T) != 2 || got.CPU[0] != nil || *got.CPU[1] != 12.35 || *got.Mem[1] != 200 || got.MemLimit != 4<<30 || got.CPULimit != 2 {
		t.Fatalf("metrics = %+v", got)
	}
	if monitor.after != 1000 || monitor.touched == 0 {
		t.Fatalf("after %d, touched %d", monitor.after, monitor.touched)
	}
	// A session without samples yet still answers, with empty columns.
	delete(monitor.sessions, id)
	expect(t, f.request("GET", location+"/metrics", f.first, nil, false), 200, `"t":[]`)
	expect(t, f.request("GET", location+"/metrics?after=x", f.first, nil, false), 400, "")
	expect(t, f.request("GET", "/web/projects/"+p.ID+"/sessions/missing123/metrics", f.first, nil, false), 404, "")
}

func TestSessionChanges(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	location := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")
	changes := location + "/changes"

	// The header switches between the conversation and the changes.
	chat := f.request("GET", location, f.first, nil, false)
	expect(t, chat, 200, `<div class="admin-header-title"><h1`)
	expect(t, chat, 200, `<a href="`+location+`" class="session-tab" aria-current="page">`)
	expect(t, chat, 200, `<a href="`+changes+`" class="session-tab">`)

	// The Changes tab keeps the header and loads the diff after the page.
	page := f.request("GET", changes, f.first, nil, false)
	expect(t, page, 200, `<a href="`+changes+`" class="session-tab" aria-current="page">`)
	expect(t, page, 200, `hx-get="`+changes+`/diff" hx-trigger="load"`)
	expect(t, page, 200, `popovertarget="session-menu"`)
	expect(t, page, 200, `<script src="/web/assets/changes.js" defer>`)
	if strings.Contains(page.Body.String(), `x-data="sessionChat"`) {
		t.Error("the Changes tab renders the conversation")
	}

	diff := f.request("GET", changes+"/diff", f.first, nil, true)
	expect(t, diff, 200, `<strong>3 files</strong> changed`)
	expect(t, diff, 200, `<span class="changes-base">against <code>main</code></span>`)
	body := diff.Body.String()
	// Directories come first in the list, and the diffs follow its order.
	if src, readme := strings.Index(body, `id="file-1" class="changes-file" data-changes-file data-path="src/app.go"`), strings.Index(body, `data-path="README.md"`); src < 0 || readme < 0 {
		t.Fatalf("diff is missing files:\n%s", body)
	}
	for _, want := range []string{
		`<span class="changes-dir-name" title="src">`,
		// A file's status colours its name, and screen readers hear it.
		`data-changes-link="file-1" data-status="added"`,
		`<span class="sr-only">, added</span>`,
		`<td class="changes-ln" data-ln="2"></td><td class="changes-ln" data-ln=""></td>`,
		`old &lt;/script&gt;`,
		// Lockfiles wait for a click.
		`data-path="go.sum" data-fingerprint=`,
		`Generated files are not shown by default.`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("changes are missing %q", want)
		}
	}
	if !strings.Contains(body[strings.Index(body, `data-path="go.sum" data-fingerprint=`):], `data-hidden`) {
		t.Error("the lockfile's diff is not hidden")
	}

	expect(t, f.request("GET", "/web/projects/"+p.ID+"/sessions/missing123/changes", f.first, nil, false), 404, "")
	expect(t, f.request("GET", "/web/projects/"+p.ID+"/sessions/missing123/changes/diff", f.first, nil, true), 404, "")
}

func TestRenameSession(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	location := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")
	rename := location + "/rename"

	// The header and the sidebar each offer a button that opens the page's
	// one rename dialog.
	page := f.request("GET", location, f.first, nil, false)
	body := page.Body.String()
	for _, want := range []string{
		`<button type="button" class="session-rename-button" data-rename-action="` + rename + `" data-rename-title="New session"`,
		`<button type="button" class="admin-nav-action" data-rename-action="` + rename + `" data-rename-title="New session"`,
		`<dialog id="rename-session-dialog"`,
		`<input type="hidden" name="return" value="` + location + `">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("session page is missing %q", want)
		}
	}
	if n := strings.Count(body, `id="rename-session-dialog"`); n != 1 {
		t.Errorf("page has %d rename dialogs", n)
	}

	// Renaming returns to the page the dialog opened on.
	changes := location + "/changes"
	w := f.request("POST", rename, f.first, url.Values{"title": {"  Fix the login  "}, "return": {changes}}, false)
	if w.Code != 303 || w.Header().Get("Location") != changes {
		t.Fatalf("rename returned %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, f.request("GET", location, f.first, nil, false), 200, `>Fix the login</h1>`)
	expect(t, f.request("GET", location, f.first, nil, false), 200, `<span class="min-w-0 flex-1 truncate">Fix the login</span>`)

	expect(t, f.request("POST", rename, f.first, url.Values{"title": {"   "}}, false), 400, "")
	expect(t, f.request("POST", "/web/projects/"+p.ID+"/sessions/missing123/rename", f.first, url.Values{"title": {"x"}}, false), 404, "")
}

func TestDefaultProfileInSettingsAndSessions(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	if err := f.sdk.SaveProfile(t.Context(), f.first.owner, llm.Profile{ID: "fast", Name: "Fast", ConnectionID: "openai-main", Model: "gpt-4.1-mini"}); err != nil {
		t.Fatal(err)
	}
	// First profile ("builder") is default initially.
	settings := f.request("GET", "/web/settings/llm", f.first, nil, false)
	expect(t, settings, 200, `<span class="badge shrink-0" data-variant="secondary">Default</span>`)
	expect(t, settings, 200, `action="/web/settings/llm-profiles/fast/default"`)

	// Switching default in Settings redirects back and highlights the new default.
	w := f.request("POST", "/web/settings/llm-profiles/fast/default", f.first, nil, false)
	if w.Code != 303 || w.Header().Get("Location") != "/web/settings/llm?saved=fast#profile-fast" {
		t.Fatalf("set default returned %d %q", w.Code, w.Header().Get("Location"))
	}
	if def, err := f.sdk.DefaultProfile(t.Context(), f.first.owner); err != nil || def != "fast" {
		t.Fatalf("DefaultProfile() = %q, %v", def, err)
	}

	// New sessions pick the default profile when none is explicitly requested.
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	location := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")
	id := location[strings.LastIndex(location, "/")+1:]
	s, err := f.builds.sessions.Get(t.Context(), id)
	if err != nil || s.ProfileID != "fast" {
		t.Fatalf("session profile = %q, want %q (err=%v)", s.ProfileID, "fast", err)
	}
}

func TestStartingSessionShowsChatSkeleton(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	// Render the starting session page directly via SessionDetail to verify skeleton markup.
	var body strings.Builder
	view := pages.SessionPage{
		ID:        "sess12345678",
		ProjectID: p.ID,
		URL:       "/web/projects/" + p.ID + "/sessions/sess12345678",
		Title:     session.DefaultTitle,
		Status:    pages.SessionStarting,
		Branch:    "mobius/session/sess12345678",
		Chat:      pages.ChatView{Enabled: true},
	}
	if err := pages.SessionDetail(view).Render(t.Context(), &body); err != nil {
		t.Fatal(err)
	}
	html := body.String()
	for _, want := range []string{
		`data-state="starting"`,
		`data-starting="true"`,
		`data-chat-skeleton`,
		`id="chat-input"`,
		`x-bind:disabled="starting || sending"`,
		`aria-label="Send"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("starting session page missing %q", want)
		}
	}
	// Textarea must remain ready to type (not disabled).
	idx := strings.Index(html, `id="chat-input"`)
	end := strings.Index(html[idx:], `</textarea>`)
	if idx < 0 || end < 0 || strings.Contains(html[idx:idx+end], "disabled") {
		t.Errorf("chat-input textarea should not be disabled while starting")
	}
}

func TestStarSession(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}

	loc1 := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, loc1+"/status", "Session ready")
	loc2 := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, loc2+"/status", "Session ready")
	id1 := loc1[strings.LastIndex(loc1, "/")+1:]
	id2 := loc2[strings.LastIndex(loc2, "/")+1:]

	// Session header renders the unstarred star button initially.
	page := f.request("GET", loc2, f.first, nil, false)
	if page.Code != 200 {
		t.Fatalf("GET %s = %d", loc2, page.Code)
	}
	if !strings.Contains(page.Body.String(), `class="session-star-button" data-starred="false"`) {
		t.Fatalf("expected unstarred header button on session page")
	}

	// Standard form POST stars session 2 and redirects back.
	w := f.request("POST", loc2+"/star", f.first, url.Values{"starred": {"true"}, "return": {loc2}}, false)
	if w.Code != 303 || w.Header().Get("Location") != loc2 {
		t.Fatalf("POST star = %d %q, want 303 %q", w.Code, w.Header().Get("Location"), loc2)
	}

	// Sidebar now pins session 2 above session 1 and shows its star badge.
	page = f.request("GET", loc2, f.first, nil, false)
	html := page.Body.String()
	if !strings.Contains(html, `class="session-star-button" data-starred="true"`) {
		t.Fatalf("expected starred header button after starring")
	}
	pos2 := strings.Index(html, `data-session-id="`+id2+`" data-starred="true"`)
	pos1 := strings.Index(html, `data-session-id="`+id1+`" data-starred="false"`)
	if pos2 < 0 || pos1 < 0 || pos2 > pos1 {
		t.Fatalf("expected starred session %s before unstarred %s in sidebar (pos2=%d, pos1=%d)", id2, id1, pos2, pos1)
	}

	// AJAX POST with Mobius-Nav header unstars and returns JSON.
	req := httptest.NewRequest("POST", "http://127.0.0.1"+loc2+"/star", strings.NewReader("starred=false"))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Mobius-Nav", "1")
	req.Header.Set("Origin", "http://127.0.0.1")
	req.AddCookie(&http.Cookie{Name: "mobius_access", Value: f.first.token})
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"starred":false`) {
		t.Fatalf("AJAX unstar = %d %q", rec.Code, rec.Body.String())
	}

	// Starring a missing session returns 404.
	missing := f.request("POST", "/web/projects/"+p.ID+"/sessions/missing12345/star", f.first, url.Values{"starred": {"true"}}, false)
	if missing.Code != 404 {
		t.Fatalf("missing session star = %d, want 404", missing.Code)
	}
}

func TestNavSessionsStatusEndpoint(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	location := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")
	id := location[strings.LastIndex(location, "/")+1:]

	// Sidebar rows carry data-session-id so nav.js can update dots in place.
	page := f.request("GET", "/web/", f.first, nil, false)
	expect(t, page, 200, `data-session-id="`+id+`"`)

	// Status endpoint returns live lifecycle state and title for owned sessions.
	w := f.request("GET", "/web/sessions/status", f.first, nil, false)
	if w.Code != 200 {
		t.Fatalf("GET /web/sessions/status = %d", w.Code)
	}
	var got map[string]struct {
		Status string `json:"status"`
		Label  string `json:"label"`
		Title  string `json:"title"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	state, ok := got[id]
	validStatus := (state.Status == "live" && state.Label == "Sandbox running") ||
		(state.Status == "idle" && state.Label == "Sandbox stopped")
	if !ok || !validStatus || state.Title != session.DefaultTitle {
		t.Fatalf("status[%s] = %+v (ok=%v)", id, state, ok)
	}

	// Unauthenticated callers cannot read session statuses.
	unauth := httptest.NewRecorder()
	f.router.ServeHTTP(unauth, httptest.NewRequest("GET", "/web/sessions/status", nil))
	if unauth.Code != 303 {
		t.Fatalf("unauthenticated GET /web/sessions/status = %d, want 303", unauth.Code)
	}
}

func TestDefaultHarnessSetting(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	warm := 0.7
	if err := f.sdk.SaveProfile(t.Context(), f.first.owner, llm.Profile{ID: "warm", Name: "Warm", ConnectionID: "openai-main", Model: "gpt-5", Temperature: &warm}); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/web/settings/llm", f.first, nil, false)
	expect(t, page, 200, `id="harness"`)
	expect(t, page, 200, `value="opencode" checked`)
	if more := f.request("GET", "/web/settings", f.first, nil, false); strings.Contains(more.Body.String(), `name="harness"`) {
		t.Fatal("More settings offers the default harness; it belongs on the LLM page")
	}

	if w := f.request("POST", "/web/settings/harness", f.first, url.Values{"harness": {"unknown"}}, false); w.Code != 400 {
		t.Fatalf("unknown harness returned %d", w.Code)
	}
	w := f.request("POST", "/web/settings/harness", f.first, url.Values{"harness": {"claude"}}, false)
	if w.Code != 303 || w.Header().Get("Location") != "/web/settings/llm?harness=saved#harness" {
		t.Fatalf("save claude harness returned %d %q", w.Code, w.Header().Get("Location"))
	}
	page = f.request("GET", "/web/settings/llm?harness=saved", f.first, nil, false)
	expect(t, page, 200, `value="claude" checked`)

	w = f.request("POST", "/web/settings/harness", f.first, url.Values{"harness": {"codex"}}, false)
	if w.Code != 303 || w.Header().Get("Location") != "/web/settings/llm?harness=saved#harness" {
		t.Fatalf("save harness returned %d %q", w.Code, w.Header().Get("Location"))
	}
	page = f.request("GET", "/web/settings/llm?harness=saved", f.first, nil, false)
	expect(t, page, 200, `value="codex" checked`)
	expect(t, page, 200, `role="status">Saved.</p>`)

	// New sessions run the default harness, and offer only profiles it can run.
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	location := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")
	id := location[strings.LastIndex(location, "/")+1:]
	s, err := f.builds.sessions.Get(t.Context(), id)
	if err != nil || s.HarnessKind != session.HarnessCodex || s.ProfileID != "builder" {
		t.Fatalf("session = %+v, %v", s, err)
	}
	sessionPage := f.request("GET", location, f.first, nil, false)
	if body := sessionPage.Body.String(); sessionPage.Code != 200 || !strings.Contains(body, `value="builder"`) || strings.Contains(body, `value="warm"`) {
		t.Fatalf("session page offers a profile Codex cannot run: %d", sessionPage.Code)
	}
}

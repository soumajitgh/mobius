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

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

// scriptedRunner reports every session as started.
type scriptedRunner struct{}

func (scriptedRunner) EnsureSessionRunning(_ context.Context, _, _ string) error { return nil }
func (scriptedRunner) StopSession(_ context.Context, _, _ string) error          { return nil }
func (scriptedRunner) RemoveSession(_ context.Context, _, _ string) error        { return nil }

func (scriptedRunner) ExecSession(_ context.Context, _, _ string, argv []string, stdin io.Reader, stdout, _ io.Writer) (int, error) {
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
	f := newFixture(t, nil, withSandboxes)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	projectPath := "/web/projects/" + p.ID
	newSession := projectPath + "/sessions"

	// Without a built sandbox the sidebar offers no button and creating is refused.
	page := f.request("GET", "/web/", f.first, nil, false)
	if strings.Contains(page.Body.String(), `action="`+newSession+`"`) {
		t.Fatal("sidebar offered a new session before the sandbox was built")
	}
	w := f.request("POST", newSession, f.first, nil, false)
	if w.Code != 303 || w.Header().Get("Location") != "/web/projects?notice=sandbox" {
		t.Fatalf("create without a sandbox returned %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, f.request("GET", "/web/projects?notice=sandbox", f.first, nil, false), 200, "Sessions start once the project&#39;s sandbox is built")

	f.builds.mu.Lock()
	f.builds.boxes[p.ID] = &sandbox.Sandbox{ProjectID: p.ID, Stage: "ready", ImageID: "sha256:" + strings.Repeat("a", 64), ProfileID: "builder"}
	f.builds.mu.Unlock()
	page = f.request("GET", "/web/", f.first, nil, false)
	expect(t, page, 200, `<form method="post" action="`+newSession+`">`)
	expect(t, page, 200, `aria-label="New session in demo"`)

	// The sidebar button posts no profile: the first usable profile is used.
	w = f.request("POST", newSession, f.first, nil, false)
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
	expect(t, page, 200, `<span class="min-w-0 flex-1 truncate">Session 1</span>`)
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
	f := newFixture(t, nil, withSandboxes)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "empty"})
	if err != nil {
		t.Fatal(err)
	}
	f.builds.mu.Lock()
	f.builds.boxes[p.ID] = &sandbox.Sandbox{ProjectID: p.ID, Stage: "ready", ImageID: "sha256:" + strings.Repeat("a", 64)}
	f.builds.mu.Unlock()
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

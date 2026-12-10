package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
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
		Type: protocol.EventReady, Worktree: protocol.Worktree(req.Session), Branch: protocol.Branch(req.Session),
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
	projectPage := "/web/projects/" + p.ID
	newSession := projectPage + "/sessions"

	// Without a built sandbox the sidebar offers no button and creating is refused.
	page := f.request("GET", projectPage, f.first, nil, false)
	expect(t, page, 200, "Sessions start once the sandbox is built.")
	if strings.Contains(page.Body.String(), `action="`+newSession+`"`) {
		t.Fatal("sidebar offered a new session before the sandbox was built")
	}
	w := f.request("POST", newSession, f.first, nil, false)
	if w.Code != 303 || w.Header().Get("Location") != projectPage+"?notice=sandbox" {
		t.Fatalf("create without a sandbox returned %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, f.request("GET", projectPage+"?notice=sandbox", f.first, nil, false), 200, "Sessions start once the project&#39;s sandbox is built")

	f.builds.mu.Lock()
	f.builds.boxes[p.ID] = &sandbox.Sandbox{ProjectID: p.ID, Stage: "ready", ImageID: "sha256:" + strings.Repeat("a", 64), ProfileID: "builder"}
	f.builds.mu.Unlock()
	page = f.request("GET", projectPage, f.first, nil, false)
	expect(t, page, 200, `<form class="admin-nav-project-action" method="post" action="`+newSession+`">`)
	expect(t, page, 200, `aria-label="New session in demo"`)

	// The sidebar button posts no profile: the sandbox's build profile is used.
	w = f.request("POST", newSession, f.first, nil, false)
	location := w.Header().Get("Location")
	if w.Code != 303 || !strings.HasPrefix(location, projectPage+"/sessions/") {
		t.Fatalf("create session returned %d %q", w.Code, location)
	}
	id := strings.TrimPrefix(location, projectPage+"/sessions/")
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
	expect(t, page, 200, "/workspace")
	expect(t, page, 200, "Builder · gpt-5")
	expect(t, page, 200, `x-data="sessionChat"`)
	expect(t, page, 200, `data-stream="`+location+`/stream"`)
	expect(t, page, 200, "Ask the agent to work on this project")
	expect(t, page, 200, `class="admin-nav-session" aria-current="page">Session 1</a>`)
	expect(t, f.request("GET", projectPage, f.first, nil, false), 200, `href="`+location+`"`)

	// The old address redirects, and another project's path does not find it.
	if w := f.request("GET", "/web/sessions/"+id, f.first, nil, false); w.Code != 301 || w.Header().Get("Location") != location {
		t.Fatalf("old session address returned %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, f.request("GET", "/web/projects/"+uuid.NewString()+"/sessions/"+id, f.first, nil, false), 404, "")
	expect(t, f.request("POST", newSession, f.first, url.Values{"profile": {"other"}}, false), 303, "")

	expect(t, f.request("POST", location+"/start", f.first, nil, false), 303, "")
	f.waitFor(t, location+"/status", "Session ready")

	expect(t, f.request("GET", projectPage+"/sessions/"+uuid.NewString(), f.first, nil, false), 404, "")
	w = f.request("POST", location+"/delete", f.first, nil, false)
	if w.Code != 303 || w.Header().Get("Location") != projectPage {
		t.Fatalf("delete returned %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, f.request("GET", location, f.first, nil, false), 404, "")
}

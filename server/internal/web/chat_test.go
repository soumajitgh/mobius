package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/session"
)

// fakeConversation keeps transcripts in memory and lets a test push events.
type fakeConversation struct {
	mu       sync.Mutex
	events   map[string][]session.Event
	running  map[string]bool
	profiles map[string]string
	approval map[string]session.Approval
	answers  []string
	live     chan session.Event
}

func newFakeConversation() *fakeConversation {
	return &fakeConversation{events: map[string][]session.Event{}, running: map[string]bool{}, profiles: map[string]string{}, approval: map[string]session.Approval{}, live: make(chan session.Event, 16)}
}

func (f *fakeConversation) record(id string, events ...session.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range events {
		e.Seq = int64(len(f.events[id]) + 1)
		f.events[id] = append(f.events[id], e)
	}
}

func (f *fakeConversation) Transcript(_ context.Context, id string) (session.Transcript, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return session.Transcript{Events: append([]session.Event(nil), f.events[id]...), Running: f.running[id]}, nil
}

func (f *fakeConversation) Subscribe(ctx context.Context, id string, after int64) (<-chan session.Event, error) {
	f.mu.Lock()
	var backlog []session.Event
	for _, e := range f.events[id] {
		if e.Seq > after {
			backlog = append(backlog, e)
		}
	}
	f.mu.Unlock()
	out := make(chan session.Event)
	go func() {
		defer close(out)
		for _, e := range backlog {
			select {
			case out <- e:
			case <-ctx.Done():
				return
			}
		}
		for {
			select {
			case e := <-f.live:
				select {
				case out <- e:
				case <-ctx.Done():
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func (f *fakeConversation) Send(_ context.Context, id, text string) error {
	f.mu.Lock()
	running := f.running[id]
	f.running[id] = true
	f.mu.Unlock()
	if running {
		return session.ErrBusy
	}
	f.record(id, session.Event{Type: session.EventUserMessage, ItemID: "user-" + text, Text: text})
	return nil
}

func (f *fakeConversation) Cancel(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running[id] = false
	return nil
}

func (f *fakeConversation) SetProfile(_ context.Context, id, profileID string) error {
	f.mu.Lock()
	running := f.running[id]
	if !running {
		f.profiles[id] = profileID
	}
	f.mu.Unlock()
	if running {
		return session.ErrBusy
	}
	f.record(id, session.Event{Type: session.EventProfileChanged, Profile: &session.ProfileRef{ID: profileID, Name: "Builder", Model: "gpt-5"}})
	return nil
}

func (f *fakeConversation) SetApproval(_ context.Context, id string, approval session.Approval) error {
	f.mu.Lock()
	running := f.running[id]
	if !running {
		f.approval[id] = approval
	}
	f.mu.Unlock()
	if running {
		return session.ErrBusy
	}
	f.record(id, session.Event{Type: session.EventApprovalChanged, Text: string(approval)})
	return nil
}

func (f *fakeConversation) ReplyPermission(_ context.Context, id, item, option string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.events[id] {
		if e.Type == session.EventPermissionResolved && e.ItemID == item {
			return session.ErrInvalid
		}
	}
	f.answers = append(f.answers, item+"="+option)
	return nil
}

// readySession creates a project with a built sandbox and a ready session,
// and returns the session's page and ID.
func readySession(t *testing.T, f fixture) (string, string) {
	t.Helper()
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	f.builds.mu.Lock()
	f.builds.boxes[p.ID] = &sandbox.Sandbox{ProjectID: p.ID, Stage: "ready", ImageID: "sha256:" + strings.Repeat("a", 64), ProfileID: "builder"}
	f.builds.mu.Unlock()
	location := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false).Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")
	return location, strings.TrimPrefix(location, "/web/projects/"+p.ID+"/sessions/")
}

func TestSessionTranscript(t *testing.T) {
	f := newFixture(t, nil, withSandboxes)
	location, id := readySession(t, f)
	chat := f.builds.chat
	chat.record(id,
		session.Event{Type: session.EventUserMessage, ItemID: "u1", Text: "Add a <b>README</b>"},
		session.Event{Type: session.EventTurnStarted},
		session.Event{Type: session.EventAgentThought, ItemID: "th1", Text: "Look at the tree first."},
		session.Event{Type: session.EventToolCall, ItemID: "call:1", Tool: &session.ToolCall{Title: "README.md", Kind: session.ToolEdit, Status: session.ToolInProgress}},
		session.Event{Type: session.EventToolCall, ItemID: "call:1", Tool: &session.ToolCall{
			Title: "README.md", Kind: session.ToolEdit, Status: session.ToolCompleted, Locations: []string{"README.md"},
			Content: []session.ToolContent{{Type: session.ContentDiff, Path: "README.md", OldText: "a\nb\nc\n", NewText: "a\nB\nc\n"}},
		}},
		session.Event{Type: session.EventToolCall, ItemID: "call2", Tool: &session.ToolCall{
			Title: "go test ./...", Kind: session.ToolExecute, Status: session.ToolFailed,
			Content: []session.ToolContent{{Type: session.ContentTerminal, Text: "FAIL demo"}},
		}},
		session.Event{Type: session.EventPlan, ItemID: "plan", Plan: []session.PlanEntry{{Content: "Write it", Status: session.PlanCompleted}, {Content: "Test it", Status: session.PlanInProgress}}},
		session.Event{Type: session.EventAgentMessage, ItemID: "m1", Text: "Added README.md."},
		session.Event{Type: session.EventTurnEnded, StopReason: "cancelled"},
	)

	page := f.request("GET", location, f.first, nil, false)
	body := page.Body.String()
	expect(t, page, 200, `data-after="9"`)
	expect(t, page, 200, "Add a &lt;b&gt;README&lt;/b&gt;")
	expect(t, page, 200, `<li id="chat-call_1" class="chat-item" data-kind="tool">`)
	expect(t, page, 200, `<span class="chat-tool-state">Done</span>`)
	expect(t, page, 200, `data-op="remove"><span class="chat-diff-marker" aria-hidden="true">-</span>b</span>`)
	expect(t, page, 200, `data-op="add"><span class="chat-diff-marker" aria-hidden="true">+</span>B</span>`)
	expect(t, page, 200, `<pre class="chat-output" data-terminal>FAIL demo</pre>`)
	expect(t, page, 200, "Test it")
	expect(t, page, 200, "Added README.md.")
	expect(t, page, 200, `<p class="chat-turn">Stopped.</p>`)
	if strings.Count(body, `id="chat-call_1"`) != 1 {
		t.Fatal("a tool call's updates were not folded into one entry")
	}
	if strings.Contains(body, "Ask the agent to work on this project") {
		t.Fatal("a session with a transcript showed the empty state")
	}

	// A plain form sends a message and returns to the page; a second one
	// while the turn runs is refused.
	w := f.request("POST", location+"/messages", f.first, url.Values{"text": {" Run the tests "}}, false)
	if w.Code != 303 || w.Header().Get("Location") != location {
		t.Fatalf("send returned %d %q", w.Code, w.Header().Get("Location"))
	}
	w = f.request("POST", location+"/messages", f.first, url.Values{"text": {"again"}}, false)
	if w.Header().Get("Location") != location+"?notice=busy" {
		t.Fatalf("a busy session accepted a message: %q", w.Header().Get("Location"))
	}
	expect(t, f.request("GET", location+"?notice=busy", f.first, nil, false), 200, "The agent is still working.")
	expect(t, f.request("GET", location, f.first, nil, false), 200, "Run the tests")

	// The chat script gets status codes instead of redirects.
	chatPost := func(path string, values url.Values) int {
		r := httptest.NewRequest("POST", "http://127.0.0.1"+path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://127.0.0.1")
		r.Header.Set("Mobius-Chat", "1")
		r.AddCookie(&http.Cookie{Name: "mobius_access", Value: f.first.token})
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		return w.Code
	}
	if code := chatPost(location+"/messages", url.Values{"text": {"again"}}); code != http.StatusConflict {
		t.Fatalf("busy send returned %d", code)
	}
	if code := chatPost(location+"/cancel", nil); code != http.StatusNoContent {
		t.Fatalf("cancel returned %d", code)
	}
	if code := chatPost(location+"/messages", url.Values{"text": {"  "}}); code != http.StatusBadRequest {
		t.Fatalf("empty send returned %d", code)
	}
	if code := chatPost(location+"/messages", url.Values{"text": {"next"}}); code != http.StatusAccepted {
		t.Fatalf("send returned %d", code)
	}

	// The profile switches only between turns, and only to the owner's own
	// profiles.
	if code := chatPost(location+"/profile", url.Values{"profile": {"builder"}}); code != http.StatusConflict {
		t.Fatalf("switch during a turn returned %d", code)
	}
	chatPost(location+"/cancel", nil)
	if code := chatPost(location+"/profile", url.Values{"profile": {"someone-elses"}}); code != http.StatusBadRequest {
		t.Fatalf("switch to an unknown profile returned %d", code)
	}
	if code := chatPost(location+"/profile", url.Values{"profile": {"builder"}}); code != http.StatusNoContent {
		t.Fatalf("switch returned %d", code)
	}
	if chat.profiles[id] != "builder" {
		t.Fatalf("profile = %q", chat.profiles[id])
	}
	page = f.request("GET", location, f.first, nil, false)
	expect(t, page, 200, `<p class="chat-turn">Switched to Builder · gpt-5. The next message runs on it.</p>`)
	expect(t, page, 200, `<select id="chat-profile" class="select session-profile-select" name="profile" form="chat-profile-form"`)
}

func TestSessionPermissions(t *testing.T) {
	f := newFixture(t, nil, withSandboxes)
	location, id := readySession(t, f)
	chat := f.builds.chat
	options := []session.PermissionOption{{ID: "once", Name: "Allow once", Kind: "allow_once"}, {ID: "no", Name: "Reject", Kind: "reject_once"}}
	tool := &session.ToolCall{Title: "rm -rf build", Kind: session.ToolExecute, Status: "pending"}
	chat.record(id,
		session.Event{Type: session.EventTurnStarted},
		session.Event{Type: session.EventPermissionRequested, ItemID: "t1-permission-1", Tool: tool, Permission: &session.Permission{Options: options}},
	)
	chat.mu.Lock()
	chat.running[id] = true
	chat.mu.Unlock()

	page := f.request("GET", location, f.first, nil, false)
	expect(t, page, 200, "The agent asks to run rm -rf build")
	expect(t, page, 200, `form="chat-permission-form" name="answer" value="t1-permission-1 once">Allow once</button>`)
	expect(t, page, 200, `<form id="chat-permission-form" method="post" action="`+location+`/permission"`)

	w := f.request("POST", location+"/permission", f.first, url.Values{"answer": {"t1-permission-1 once"}}, false)
	if w.Code != 303 || len(chat.answers) != 1 || chat.answers[0] != "t1-permission-1=once" {
		t.Fatalf("answer returned %d, answers %v", w.Code, chat.answers)
	}

	chat.record(id, session.Event{Type: session.EventPermissionResolved, ItemID: "t1-permission-1", Tool: tool, Permission: &session.Permission{Options: options, Selected: "once"}})
	page = f.request("GET", location, f.first, nil, false)
	expect(t, page, 200, `<p class="chat-permission-answer">You answered: Allow once</p>`)
	if strings.Count(page.Body.String(), `id="chat-t1-permission-1"`) != 1 || strings.Contains(page.Body.String(), `name="answer"`) {
		t.Fatal("an answered request still offers answers")
	}
	w = f.request("POST", location+"/permission", f.first, url.Values{"answer": {"t1-permission-1 no"}}, false)
	if w.Header().Get("Location") != location+"?notice=answered" {
		t.Fatalf("a second answer returned %q", w.Header().Get("Location"))
	}

	// The approval policy changes only between turns.
	if w := f.request("POST", location+"/approval", f.first, url.Values{"approval": {"ask"}}, false); w.Header().Get("Location") != location+"?notice=approval-busy" {
		t.Fatalf("approval during a turn returned %q", w.Header().Get("Location"))
	}
	chat.mu.Lock()
	chat.running[id] = false
	chat.mu.Unlock()
	f.request("POST", location+"/approval", f.first, url.Values{"approval": {"ask"}}, false)
	if chat.approval[id] != session.ApprovalAsk {
		t.Fatalf("approval = %q", chat.approval[id])
	}
	expect(t, f.request("GET", location, f.first, nil, false), 200, "The agent now asks before running commands or editing files.")
}

func TestSessionStream(t *testing.T) {
	f := newFixture(t, nil, withSandboxes)
	location, id := readySession(t, f)
	chat := f.builds.chat
	chat.record(id,
		session.Event{Type: session.EventUserMessage, ItemID: "u1", Text: "first"},
		session.Event{Type: session.EventUserMessage, ItemID: "u2", Text: "second\nline"},
	)
	chat.live <- session.Event{Type: session.EventTurnStarted, Seq: 3}
	chat.live <- session.Event{Type: session.EventAgentMessage, ItemID: "m1", Delta: true, Text: "Hel"}
	chat.live <- session.Event{Type: session.EventAgentMessage, ItemID: "m1", Seq: 4, Text: "Hello"}
	chat.live <- session.Event{Type: session.EventToolCall, ItemID: "c1", Transient: true, Tool: &session.ToolCall{Title: "go test", Kind: session.ToolExecute, Status: session.ToolInProgress}}

	// The stream outlives the dashboard's request timeout; the test ends it.
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, "GET", "http://127.0.0.1"+location+"/stream?after=0", nil)
	r.Header.Set("Last-Event-ID", "1")
	r.AddCookie(&http.Cookie{Name: "mobius_access", Value: f.first.token})
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)

	body := w.Body.String()
	if w.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream returned %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if strings.Contains(body, "first") {
		t.Fatal("the stream replayed an event before Last-Event-ID")
	}
	for _, want := range []string{
		"id: 2\nevent: item\ndata: <li id=\"chat-u2\" class=\"chat-item\" data-kind=\"user\"><div class=\"chat-bubble\"><p class=\"chat-text\">second\ndata: line</p>",
		"event: state\ndata: running\n\nid: 3\nevent: item\ndata: \n\n",
		`event: delta` + "\n" + `data: {"item":"chat-m1","kind":"agent","text":"Hel"}`,
		"id: 4\nevent: item\ndata: <li id=\"chat-m1\"",
		// A transient entry has no ID, so it does not move the cursor.
		"\n\nevent: item\ndata: <li id=\"chat-c1\"",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("stream lacks %q in:\n%s", want, body)
		}
	}
}

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/identity"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/push"
	"github.com/soumajitgh/mobius/server/internal/session"
)

// fakeSessions keeps sessions and their events in memory.
type fakeSessions struct {
	mu       sync.Mutex
	sessions map[string]*session.Session
	events   map[string][]session.Event
	running  map[string]bool
	live     chan session.Event
}

func newFakeSessions() *fakeSessions {
	return &fakeSessions{sessions: map[string]*session.Session{}, events: map[string][]session.Event{}, running: map[string]bool{}, live: make(chan session.Event, 8)}
}

func (f *fakeSessions) Create(_ context.Context, req session.CreateRequest) (*session.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := &session.Session{ID: nanoid.New(), ProjectID: req.ProjectID, OwnerID: req.OwnerID, ProfileID: req.ProfileID, Title: "Session 1", Status: session.Starting, Approval: session.ApprovalAuto, CreatedAt: time.Now()}
	f.sessions[s.ID] = s
	return s, nil
}

func (f *fakeSessions) Start(context.Context, string) error { return nil }

func (f *fakeSessions) Get(_ context.Context, id string) (*session.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[id]
	if !ok {
		return nil, session.ErrNotFound
	}
	copy := *s
	return &copy, nil
}

func (f *fakeSessions) List(_ context.Context, projectID string) ([]session.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []session.Session
	for _, s := range f.sessions {
		if s.ProjectID == projectID {
			out = append(out, *s)
		}
	}
	return out, nil
}

func (f *fakeSessions) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, id)
	return nil
}

func (f *fakeSessions) Running(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[id]
}

func (f *fakeSessions) Transcript(_ context.Context, id string) (session.Transcript, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return session.Transcript{Events: append([]session.Event(nil), f.events[id]...), Running: f.running[id]}, nil
}

func (f *fakeSessions) Subscribe(ctx context.Context, id string, after int64) (<-chan session.Event, error) {
	tr, _ := f.Transcript(ctx, id)
	out := make(chan session.Event)
	go func() {
		defer close(out)
		for _, e := range tr.Events {
			if e.Seq > after {
				select {
				case out <- e:
				case <-ctx.Done():
					return
				}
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

func (f *fakeSessions) Send(_ context.Context, id, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions[id].Status != session.Ready {
		return session.ErrNotReady
	}
	if f.running[id] {
		return session.ErrBusy
	}
	f.running[id] = true
	f.events[id] = append(f.events[id], session.Event{Seq: int64(len(f.events[id]) + 1), Type: session.EventUserMessage, Text: text, Time: time.Now()})
	return nil
}

func (f *fakeSessions) Cancel(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running[id] = false
	return nil
}

func (f *fakeSessions) SetProfile(_ context.Context, id, profileID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running[id] {
		return session.ErrBusy
	}
	if profileID == "oauth" {
		return session.ErrInvalid
	}
	f.sessions[id].ProfileID = profileID
	return nil
}

func (f *fakeSessions) SetApproval(_ context.Context, id string, approval session.Approval) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if approval != session.ApprovalAuto && approval != session.ApprovalAsk {
		return session.ErrInvalid
	}
	f.sessions[id].Approval = approval
	return nil
}

func (f *fakeSessions) ReplyPermission(_ context.Context, id, item, option string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if item != "t1-permission-1" || option != "allow" {
		return session.ErrInvalid
	}
	f.events[id] = append(f.events[id], session.Event{Seq: int64(len(f.events[id]) + 1), Type: session.EventPermissionResolved, ItemID: item,
		Permission: &session.Permission{Options: []session.PermissionOption{{ID: "allow", Name: "Allow", Kind: "allow_once"}}, Selected: option}, Time: time.Now()})
	return nil
}

type fakeDevices struct {
	mu      sync.Mutex
	devices map[string]uuid.UUID
}

func (f *fakeDevices) Register(_ context.Context, owner uuid.UUID, token, platform string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if platform != "ios" && platform != "android" {
		return push.ErrInvalid
	}
	f.devices[token] = owner
	return nil
}

func (f *fakeDevices) Unregister(_ context.Context, owner uuid.UUID, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.devices[token] == owner {
		delete(f.devices, token)
	}
	return nil
}

type sessionAPI struct {
	server  *httptest.Server
	fake    *fakeSessions
	devices *fakeDevices
	owner   uuid.UUID
	project string
}

// newSessionAPI serves the session routes; the X-User header names the
// signed-in account, standing in for bearer authentication.
func newSessionAPI(t *testing.T) sessionAPI {
	return newStoppableSessionAPI(t, t.Context())
}

func newStoppableSessionAPI(t *testing.T, stopping context.Context) sessionAPI {
	fake := newFakeSessions()
	auth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, err := uuid.Parse(r.Header.Get("X-User"))
			if err != nil {
				api.WriteProblem(w, http.StatusUnauthorized, "invalid_credentials")
				return
			}
			next.ServeHTTP(w, middleware.With(r, identity.Principal{User: identity.Account{ID: id}}))
		})
	}
	r := chi.NewRouter()
	api.SessionRoutes(r, fake, auth, func(next http.Handler) http.Handler { return next })
	api.SessionStream(stopping, r, fake, auth)
	devices := &fakeDevices{devices: map[string]uuid.UUID{}}
	api.PushRoutes(r, devices, auth)
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	return sessionAPI{server: server, fake: fake, devices: devices, owner: uuid.New(), project: nanoid.New()}
}

func (a sessionAPI) do(t *testing.T, method, path, body string, user uuid.UUID) (*http.Response, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, a.server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User", user.String())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func TestSessionAPI(t *testing.T) {
	a := newSessionAPI(t)
	base := "/api/v1/projects/" + a.project + "/sessions"

	resp, created := a.do(t, "POST", base, `{"profile_id":"builder"}`, a.owner)
	if resp.StatusCode != http.StatusAccepted || created["status"] != "starting" || created["profile_id"] != "builder" {
		t.Fatalf("create = %d %v", resp.StatusCode, created)
	}
	id := created["id"].(string)
	path := base + "/" + id
	if resp.Header.Get("Location") != path {
		t.Fatalf("location = %q", resp.Header.Get("Location"))
	}

	// Another account sees neither the session nor its project's list.
	if resp, _ := a.do(t, "GET", path, "", uuid.New()); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign get = %d", resp.StatusCode)
	}
	if resp, _ := a.do(t, "GET", "/api/v1/projects/"+nanoid.New()+"/sessions/"+id, "", a.owner); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get under another project = %d", resp.StatusCode)
	}

	if resp, body := a.do(t, "POST", path+"/messages", `{"text":"hi"}`, a.owner); resp.StatusCode != http.StatusConflict || body["code"] != "session_not_ready" {
		t.Fatalf("send before ready = %d %v", resp.StatusCode, body)
	}
	a.fake.sessions[id].Status = session.Ready
	if resp, _ := a.do(t, "POST", path+"/messages", `{"text":"hi"}`, a.owner); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("send = %d", resp.StatusCode)
	}
	if resp, body := a.do(t, "POST", path+"/messages", `{"text":"again"}`, a.owner); resp.StatusCode != http.StatusConflict || body["code"] != "session_busy" {
		t.Fatalf("busy send = %d %v", resp.StatusCode, body)
	}
	if resp, body := a.do(t, "PUT", path+"/profile", `{"profile_id":"fast"}`, a.owner); resp.StatusCode != http.StatusConflict || body["code"] != "session_busy" {
		t.Fatalf("switch during a turn = %d %v", resp.StatusCode, body)
	}
	if resp, _ := a.do(t, "POST", path+"/cancel", "", a.owner); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("cancel = %d", resp.StatusCode)
	}
	if resp, body := a.do(t, "PUT", path+"/profile", `{"profile_id":"oauth"}`, a.owner); resp.StatusCode != http.StatusUnprocessableEntity || body["code"] != "invalid_profile" {
		t.Fatalf("invalid profile = %d %v", resp.StatusCode, body)
	}
	if resp, _ := a.do(t, "PUT", path+"/profile", `{"profile_id":"fast"}`, a.owner); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("switch = %d", resp.StatusCode)
	}
	if _, got := a.do(t, "GET", path, "", a.owner); got["profile_id"] != "fast" || got["running"] != false {
		t.Fatalf("session = %v", got)
	}

	if _, got := a.do(t, "GET", path, "", a.owner); got["approval"] != "auto" {
		t.Fatalf("approval = %v", got["approval"])
	}
	if resp, body := a.do(t, "PUT", path+"/approval", `{"approval":"sometimes"}`, a.owner); resp.StatusCode != http.StatusUnprocessableEntity || body["code"] != "invalid_approval" {
		t.Fatalf("invalid approval = %d %v", resp.StatusCode, body)
	}
	if resp, _ := a.do(t, "PUT", path+"/approval", `{"approval":"ask"}`, a.owner); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("approval = %d", resp.StatusCode)
	}
	if resp, body := a.do(t, "POST", path+"/permissions/t1-permission-1", `{"option_id":"never"}`, a.owner); resp.StatusCode != http.StatusConflict || body["code"] != "permission_not_pending" {
		t.Fatalf("bad answer = %d %v", resp.StatusCode, body)
	}
	if resp, _ := a.do(t, "POST", path+"/permissions/t1-permission-1", `{"option_id":"allow"}`, a.owner); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("answer = %d", resp.StatusCode)
	}
	if resp, page := a.do(t, "GET", path+"/events?after=1", "", a.owner); resp.StatusCode != http.StatusOK || len(page["events"].([]any)) != 1 ||
		page["events"].([]any)[0].(map[string]any)["permission"].(map[string]any)["selected"] != "allow" {
		t.Fatalf("resolved event = %d %v", resp.StatusCode, page)
	}
	a.fake.mu.Lock()
	a.fake.events[id] = a.fake.events[id][:1]
	a.fake.mu.Unlock()

	if resp, page := a.do(t, "GET", path+"/events?after=0", "", a.owner); resp.StatusCode != http.StatusOK || len(page["events"].([]any)) != 1 {
		t.Fatalf("events = %d %v", resp.StatusCode, page)
	}
	if resp, page := a.do(t, "GET", path+"/events?after=1", "", a.owner); len(page["events"].([]any)) != 0 {
		t.Fatalf("events after 1 = %d %v", resp.StatusCode, page)
	}
	if resp, _ := a.do(t, "GET", path+"/events?after=-1", "", a.owner); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad cursor = %d", resp.StatusCode)
	}

	resp, _ = a.do(t, "GET", base, "", a.owner)
	var list []map[string]any
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list = %d", resp.StatusCode)
	}
	req, _ := http.NewRequestWithContext(t.Context(), "GET", a.server.URL+base, nil)
	req.Header.Set("X-User", uuid.NewString())
	other, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(other.Body).Decode(&list)
	other.Body.Close()
	if len(list) != 0 {
		t.Fatalf("another account listed %v", list)
	}

	if resp, _ := a.do(t, "DELETE", path, "", a.owner); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete = %d", resp.StatusCode)
	}
	if resp, _ := a.do(t, "GET", path, "", a.owner); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("get after delete = %d", resp.StatusCode)
	}
}

func TestPushDeviceRoutes(t *testing.T) {
	a := newSessionAPI(t)
	if resp, _ := a.do(t, "PUT", "/api/v1/push-devices", `{"token":"ExponentPushToken[a]","platform":"ios"}`, a.owner); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("register = %d", resp.StatusCode)
	}
	if a.devices.devices["ExponentPushToken[a]"] != a.owner {
		t.Fatal("device not registered to the account")
	}
	if resp, body := a.do(t, "PUT", "/api/v1/push-devices", `{"token":"x","platform":"web"}`, a.owner); resp.StatusCode != http.StatusUnprocessableEntity || body["code"] != "invalid_push_device" {
		t.Fatalf("bad platform = %d %v", resp.StatusCode, body)
	}
	// Another account cannot remove the device.
	a.do(t, "DELETE", "/api/v1/push-devices?token=ExponentPushToken%5Ba%5D", "", uuid.New())
	if _, ok := a.devices.devices["ExponentPushToken[a]"]; !ok {
		t.Fatal("another account unregistered the device")
	}
	if resp, _ := a.do(t, "DELETE", "/api/v1/push-devices?token=ExponentPushToken%5Ba%5D", "", a.owner); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("unregister = %d", resp.StatusCode)
	}
	if len(a.devices.devices) != 0 {
		t.Fatal("device still registered")
	}
}

func TestSessionStreamFrames(t *testing.T) {
	a := newSessionAPI(t)
	s, _ := a.fake.Create(t.Context(), session.CreateRequest{ProjectID: a.project, OwnerID: a.owner, ProfileID: "builder"})
	now := time.Now()
	a.fake.events[s.ID] = []session.Event{
		{Seq: 1, Type: session.EventUserMessage, ItemID: "u1", Text: "first", Time: now},
		{Seq: 2, Type: session.EventTurnStarted, Time: now},
	}
	a.fake.running[s.ID] = true
	a.fake.live <- session.Event{Type: session.EventAgentMessage, ItemID: "m1", Text: "Hel", Delta: true, Time: now}
	a.fake.live <- session.Event{Type: session.EventToolCall, ItemID: "c1", Transient: true, Time: now, Tool: &session.ToolCall{Kind: "execute", Status: "in_progress", Content: []session.ToolContent{{Type: "terminal", Text: "ok"}}}}

	url := "ws" + strings.TrimPrefix(a.server.URL, "http") + "/api/v1/projects/" + a.project + "/sessions/" + s.ID + "/stream?after=1"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {a.owner.String()}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	read := func() api.SessionFrame {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var f api.SessionFrame
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	if f := read(); f.Type != "sync" || *f.After != 1 || !*f.Running {
		t.Fatalf("sync = %+v", f)
	}
	if f := read(); f.Type != "event" || *f.Event.Seq != 2 || f.Event.Type != "turn_started" {
		t.Fatalf("replayed = %+v", f)
	}
	if f := read(); f.Type != "delta" || *f.ItemId != "m1" || *f.Kind != "message" || *f.Text != "Hel" {
		t.Fatalf("delta = %+v", f)
	}
	if f := read(); f.Type != "transient" || f.Event.Seq != nil || f.Event.Tool.Status != "in_progress" || *(*f.Event.Tool.Content)[0].Text != "ok" {
		t.Fatalf("transient = %+v", f)
	}

	// Another account cannot follow the session.
	_, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {uuid.NewString()}}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign stream = %v %v", resp, err)
	}
}

func TestSessionStreamClosesOnShutdown(t *testing.T) {
	stopping, stop := context.WithCancel(t.Context())
	a := newStoppableSessionAPI(t, stopping)
	s, _ := a.fake.Create(t.Context(), session.CreateRequest{ProjectID: a.project, OwnerID: a.owner, ProfileID: "builder"})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(a.server.URL, "http") + "/api/v1/projects/" + a.project + "/sessions/" + s.ID + "/stream"
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {a.owner.String()}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatal(err)
	}
	stop()
	_, _, err = conn.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("read after shutdown = %v", err)
	}
}

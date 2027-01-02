package restapi_test

import (
	"context"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	llmhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/llm/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/gitdiff"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"go.uber.org/zap"
)

type fakeSessionHub struct {
	mu       sync.Mutex
	items    map[string]*session.Session
	running  map[string]bool
	live     map[string]bool
	events   map[string][]session.Event
	subs     map[string][]chan session.Event
	changes  map[string]session.Changes
	prDraft  map[string]session.PRDraft
	commits  map[string][]session.GitCommit
	dirty    map[string]bool
	pending  map[string]map[string]bool
	sentMsgs []string
	pushed   []string
	prReqs   []session.PRRequest
	// harness is the default harness; empty means session.DefaultHarness.
	harness string
	// browsers marks sessions whose browser runs; browser is the view
	// AttachBrowser returns.
	browsers map[string]bool
	browser  *fakeBrowserViewer
}

func (f *fakeSessionHub) DefaultHarness(context.Context, uuid.UUID) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.harness == "" {
		return session.DefaultHarness, nil
	}
	return f.harness, nil
}

func (f *fakeSessionHub) SetDefaultHarness(_ context.Context, _ uuid.UUID, kind string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.harness = kind
	return nil
}

func newFakeSessionHub() *fakeSessionHub {
	return &fakeSessionHub{
		items:   map[string]*session.Session{},
		running: map[string]bool{},
		live:    map[string]bool{},
		events:  map[string][]session.Event{},
		subs:    map[string][]chan session.Event{},
		changes: map[string]session.Changes{},
		prDraft: map[string]session.PRDraft{},
		commits: map[string][]session.GitCommit{},
		dirty:   map[string]bool{},
		pending: map[string]map[string]bool{},
	}
}

func (f *fakeSessionHub) Create(_ context.Context, req session.CreateRequest) (*session.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC()
	approval := req.Approval
	if approval == "" {
		approval = session.ApprovalAuto
	}
	s := &session.Session{
		ID:          nanoid.New(),
		ProjectID:   req.ProjectID,
		OwnerID:     req.OwnerID,
		ProfileID:   req.ProfileID,
		HarnessKind: req.Harness,
		Approval:    approval,
		Title:       "New session",
		Status:      session.Starting,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	f.items[s.ID] = s
	cp := *s
	return &cp, nil
}

func (f *fakeSessionHub) Start(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return session.ErrNotFound
	}
	if f.running[id] || s.Status == session.Starting {
		return session.ErrBusy
	}
	s.Status = session.Starting
	s.LastError = ""
	s.UpdatedAt = time.Now().UTC()
	return nil
}

func (f *fakeSessionHub) Get(_ context.Context, id string) (*session.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return nil, session.ErrNotFound
	}
	cp := *s
	return &cp, nil
}

func (f *fakeSessionHub) List(_ context.Context, projectID string) ([]session.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []session.Session
	for _, s := range f.items {
		if projectID == "" || s.ProjectID == projectID {
			out = append(out, *s)
		}
	}
	return out, nil
}

func (f *fakeSessionHub) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.items[id]; !ok {
		return session.ErrNotFound
	}
	delete(f.items, id)
	return nil
}

func (f *fakeSessionHub) Patch(ctx context.Context, id string, p session.Patch) error {
	if p.Approval != nil {
		if err := f.SetApproval(ctx, id, *p.Approval); err != nil {
			return err
		}
	}
	if p.ProfileID != nil {
		if err := f.SetProfile(ctx, id, *p.ProfileID); err != nil {
			return err
		}
	}
	if p.Title != nil {
		if err := f.Rename(ctx, id, *p.Title); err != nil {
			return err
		}
	}
	if p.Starred != nil {
		return f.SetStarred(ctx, id, *p.Starred)
	}
	return nil
}
func (f *fakeSessionHub) Rename(_ context.Context, id, title string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return session.ErrNotFound
	}
	s.Title = strings.TrimSpace(title)
	s.UpdatedAt = time.Now().UTC()
	return nil
}

func (f *fakeSessionHub) SetStarred(_ context.Context, id string, starred bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return session.ErrNotFound
	}
	if starred {
		s.StarredAt = time.Now().UTC()
	} else {
		s.StarredAt = time.Time{}
	}
	return nil
}

func (f *fakeSessionHub) Running(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[id]
}

func (f *fakeSessionHub) Live(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live[id]
}

func (f *fakeSessionHub) Transcript(_ context.Context, id string) (session.Transcript, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.items[id]; !ok {
		return session.Transcript{}, session.ErrNotFound
	}
	cp := append([]session.Event(nil), f.events[id]...)
	return session.Transcript{Events: cp, Running: f.running[id]}, nil
}

func (f *fakeSessionHub) Subscribe(ctx context.Context, id string, after int64) (<-chan session.Event, error) {
	f.mu.Lock()
	if _, ok := f.items[id]; !ok {
		f.mu.Unlock()
		return nil, session.ErrNotFound
	}
	backlog := make([]session.Event, 0)
	for _, e := range f.events[id] {
		if e.Seq > after {
			backlog = append(backlog, e)
		}
	}
	ch := make(chan session.Event, 64)
	f.subs[id] = append(f.subs[id], ch)
	f.mu.Unlock()

	out := make(chan session.Event, 64)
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
			case <-ctx.Done():
				return
			case e, ok := <-ch:
				if !ok {
					return
				}
				select {
				case out <- e:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

func (f *fakeSessionHub) emit(id string, e session.Event) {
	f.mu.Lock()
	subs := append([]chan session.Event(nil), f.subs[id]...)
	f.mu.Unlock()
	for _, ch := range subs {
		ch <- e
	}
}

func (f *fakeSessionHub) closeSubs(id string) {
	f.mu.Lock()
	subs := f.subs[id]
	delete(f.subs, id)
	f.mu.Unlock()
	for _, ch := range subs {
		close(ch)
	}
}

func (f *fakeSessionHub) Send(_ context.Context, id, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return session.ErrNotFound
	}
	if s.Status != session.Ready {
		return session.ErrNotReady
	}
	if f.running[id] {
		return session.ErrBusy
	}
	f.sentMsgs = append(f.sentMsgs, text)
	return nil
}

func (f *fakeSessionHub) CancelTurn(ctx context.Context, id, turnID string) error {
	return f.Cancel(ctx, id)
}
func (f *fakeSessionHub) Cancel(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.items[id]; !ok {
		return session.ErrNotFound
	}
	f.running[id] = false
	return nil
}

func (f *fakeSessionHub) SetProfile(_ context.Context, id, profileID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return session.ErrNotFound
	}
	if f.running[id] {
		return session.ErrBusy
	}
	s.ProfileID = profileID
	return nil
}

func (f *fakeSessionHub) SetApproval(_ context.Context, id string, approval session.Approval) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return session.ErrNotFound
	}
	if f.running[id] {
		return session.ErrBusy
	}
	s.Approval = approval
	return nil
}

func (f *fakeSessionHub) ReplyPermission(_ context.Context, id, item, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.pending[id][item] {
		return session.ErrInvalid
	}
	delete(f.pending[id], item)
	return nil
}

func (f *fakeSessionHub) Changes(_ context.Context, id string) (session.Changes, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return session.Changes{}, session.ErrNotFound
	}
	if s.Status != session.Ready {
		return session.Changes{}, session.ErrNotReady
	}
	return f.changes[id], nil
}

func (f *fakeSessionHub) DraftPR(_ context.Context, id string) (session.PRDraft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return session.PRDraft{}, session.ErrNotFound
	}
	if s.Status != session.Ready {
		return session.PRDraft{}, session.ErrNotReady
	}
	return f.prDraft[id], nil
}

func (f *fakeSessionHub) PushBranch(_ context.Context, id, commitMessage string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running[id] {
		return session.ErrBusy
	}
	f.pushed = append(f.pushed, commitMessage)
	return nil
}

func (f *fakeSessionHub) CreateOrUpdatePR(_ context.Context, id string, req session.PRRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running[id] {
		return session.ErrBusy
	}
	f.prReqs = append(f.prReqs, req)
	return nil
}

func (f *fakeSessionHub) SyncPR(_ context.Context, id string) (*session.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.items[id]
	if !ok {
		return nil, session.ErrNotFound
	}
	return s.PR, nil
}

func (f *fakeSessionHub) GitHistory(_ context.Context, id string) (bool, []session.GitCommit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dirty[id], f.commits[id], nil
}

type fakeSessionMonitor struct{}

func (fakeSessionMonitor) Touch() {}
func (fakeSessionMonitor) Latest() monitoring.Snapshot {
	return monitoring.Snapshot{}
}
func (fakeSessionMonitor) Query(monitoring.Range, int64) monitoring.Series {
	return monitoring.Series{}
}
func (fakeSessionMonitor) Session(id string, _ time.Duration, _ int64) monitoring.SessionSeries {
	cpu := 0.42
	mem := float64(128 << 20)
	return monitoring.SessionSeries{
		Now: time.UnixMilli(2000),
		Table: monitoring.Table{
			Times: []int64{1000},
			Avg: map[string][]*float64{
				monitoring.SandboxCPU(id): {&cpu},
				monitoring.SandboxMem(id): {&mem},
			},
		},
		MemLimit: 512 << 20,
		CPULimit: 2,
	}
}

type staticValidator struct{}

func (staticValidator) ValidateAPIKey(_ context.Context, provider string, _ string) ([]string, error) {
	if provider == "anthropic" {
		return []string{"claude-sonnet-5-5"}, nil
	}
	return []string{"gpt-4o", "gpt-4o-mini"}, nil
}

type sessionsFixture struct {
	handler http.Handler
	server  *httptest.Server
	token   string
	ownerID uuid.UUID
	project *project.Project
	hub     *fakeSessionHub
	llm     *llm.Service
}

func newSessionsFixture(t *testing.T) *sessionsFixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mobius.db")
	if err := database.PrepareSQLite(dbPath); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Pool.Close() })
	prov, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.Up(ctx); err != nil {
		t.Fatal(err)
	}
	secret := []byte("0123456789abcdef0123456789abcdef")
	idStore := identitysqlite.New(db.DB)
	idSvc := identity.New(idStore, secret, zap.NewNop().Sugar())
	if _, err := idSvc.Bootstrap(ctx, identity.BootstrapInput{
		Name: "Dev User", Email: "dev@example.com", Password: "password123", Confirmation: "password123",
	}); err != nil {
		t.Fatal(err)
	}
	tokens, err := idSvc.Login(ctx, identity.LoginInput{Email: "dev@example.com", Password: "password123"}, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := idSvc.Authenticate(ctx, tokens.Access)
	if err != nil {
		t.Fatal(err)
	}

	llmStore, err := filestore.New(filepath.Join(dir, "credentials", "providers.json"), secret)
	if err != nil {
		t.Fatal(err)
	}
	llmSvc := llm.NewService(llmStore, staticValidator{}, nil)
	if _, err := llmSvc.SaveAPIKey(ctx, principal.User.ID, llm.APIKeyInput{
		ID: "conn-openai", Provider: "openai", Key: "sk-test",
	}); err != nil {
		t.Fatal(err)
	}
	if err := llmSvc.SaveProfile(ctx, principal.User.ID, llm.Profile{
		ID: "prof-gpt4", Name: "GPT-4o", ConnectionID: "conn-openai", Model: "gpt-4o", Thinking: "medium",
	}); err != nil {
		t.Fatal(err)
	}
	if err := llmSvc.SaveProfile(ctx, principal.User.ID, llm.Profile{
		ID: "prof-mini", Name: "GPT-4o mini", ConnectionID: "conn-openai", Model: "gpt-4o-mini",
	}); err != nil {
		t.Fatal(err)
	}
	if err := llmSvc.SetDefaultProfile(ctx, principal.User.ID, "prof-gpt4"); err != nil {
		t.Fatal(err)
	}

	projMgr, err := project.New(ctx, db.DB, filepath.Join(dir, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := projMgr.Create(ctx, project.CreateRequest{Name: "Mobius"})
	if err != nil {
		t.Fatal(err)
	}

	hub := newFakeSessionHub()
	journal := event.New(64)
	sys := system.New(journal, time.Now)
	stream := restapi.NewSystemStream(journal)
	handler := restapi.Router(ctx, restapi.Services{
		System:        sys,
		Journal:       journal,
		SystemStream:  stream,
		Identity:      idSvc,
		LLM:           llmSvc,
		Projects:      projMgr,
		Sessions:      hub,
		Conversations: hub,
		Monitor:       fakeSessionMonitor{},
		Logger:        zap.NewNop().Sugar(),
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	return &sessionsFixture{
		handler: handler,
		server:  srv,
		token:   tokens.Access,
		ownerID: principal.User.ID,
		project: p,
		hub:     hub,
		llm:     llmSvc,
	}
}

func (f *sessionsFixture) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+f.token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func TestLLMProfilesAndSessionLifecycle(t *testing.T) {
	f := newSessionsFixture(t)

	// 1. List usable LLM profiles.
	rec := f.do("GET", "/api/v1/profiles", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/profiles status=%d body=%s", rec.Code, rec.Body.String())
	}
	var profList llmhttp.LLMProfileList
	if err := decodeData(rec.Body.Bytes(), &profList); err != nil {
		t.Fatal(err)
	}
	if len(profList.Profiles) < 2 {
		t.Fatalf("expected at least 2 profiles, got %+v", profList.Profiles)
	}
	var foundDefault bool
	for _, p := range profList.Profiles {
		if p.Id == "prof-gpt4" {
			foundDefault = p.IsDefault && p.Provider == "openai" && p.Model == "gpt-4o"
		}
	}
	if !foundDefault {
		t.Fatalf("expected default prof-gpt4 in %+v", profList.Profiles)
	}

	// 2. Create a first-class session with default profile and approval=ask.
	rec = f.do("POST", "/api/v1/sessions", `{"project_id":"`+f.project.ID+`","approval":"ask"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/sessions status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created sessionhttp.Session
	if err := decodeData(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ProfileId == nil || *created.ProfileId != "prof-gpt4" || created.Approval != sessionhttp.SessionApprovalAsk || created.Lifecycle != sessionhttp.SessionLifecycleStarting {
		t.Fatalf("unexpected created session: %+v", created)
	}
	if created.Branch == "" || created.ProjectName == nil || *created.ProjectName != "Mobius" {
		t.Fatalf("missing branch or project_name: %+v", created)
	}
	if got := rec.Header().Get("Location"); got != "/api/v1/sessions/"+created.Id {
		t.Fatalf("Location=%q", got)
	}

	// 3. Get session by global ID.
	rec = f.do("GET", "/api/v1/sessions/"+created.Id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions/{id} status=%d", rec.Code)
	}

	// 4. Filter /api/v1/sessions by project_id.
	rec = f.do("GET", "/api/v1/sessions?project_id="+f.project.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions?project_id status=%d", rec.Code)
	}
	var list sessionhttp.SessionList
	_ = decodeData(rec.Body.Bytes(), &list)
	if len(list.Sessions) != 1 || list.Sessions[0].Id != created.Id {
		t.Fatalf("unexpected list: %+v", list)
	}

	// 5. PATCH session: title, starred, profile_id, approval.
	rec = f.do("PATCH", "/api/v1/sessions/"+created.Id, `{"title":"Fix auth","starred":true,"profile_id":"prof-mini","approval":"auto"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status=%d body=%s", rec.Code, rec.Body.String())
	}
	var updated sessionhttp.Session
	_ = decodeData(rec.Body.Bytes(), &updated)
	if updated.Title != "Fix auth" || !updated.Starred || updated.ProfileId == nil || *updated.ProfileId != "prof-mini" || updated.Approval != sessionhttp.SessionApprovalAuto {
		t.Fatalf("unexpected updated session: %+v", updated)
	}

	// 6. PATCH profile_id while busy -> 409 session_busy.
	f.hub.running[created.Id] = true
	rec = f.do("PATCH", "/api/v1/sessions/"+created.Id, `{"profile_id":"prof-gpt4"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when busy, got %d body=%s", rec.Code, rec.Body.String())
	}
	f.hub.running[created.Id] = false

	// 7. POST /start while failed -> 202.
	f.hub.items[created.Id].Status = session.Failed
	rec = f.do("PUT", "/api/v1/sessions/"+created.Id+"/runtime", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /start status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 8. DELETE -> 204, then GET -> 404.
	rec = f.do("DELETE", "/api/v1/sessions/"+created.Id, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status=%d", rec.Code)
	}
	rec = f.do("GET", "/api/v1/sessions/"+created.Id, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status=%d", rec.Code)
	}
}

func TestSessionChatChangesPRAndMetrics(t *testing.T) {
	f := newSessionsFixture(t)
	s, _ := f.hub.Create(context.Background(), session.CreateRequest{
		ProjectID: f.project.ID, OwnerID: f.ownerID, ProfileID: "prof-gpt4",
	})
	f.hub.items[s.ID].Status = session.Ready
	f.hub.live[s.ID] = true
	f.hub.events[s.ID] = []session.Event{
		{Seq: 1, Type: session.EventUserMessage, ItemID: "u1", Text: "hello", Time: time.Now().UTC()},
		{Seq: 2, Type: session.EventAgentMessage, ItemID: "a1", Text: "world", Time: time.Now().UTC()},
	}
	f.hub.pending[s.ID] = map[string]bool{"perm-1": true}
	f.hub.changes[s.ID] = session.Changes{
		Base: "main",
		Files: []gitdiff.File{
			{
				NewPath: "go.sum", Status: gitdiff.Modified, Additions: 2, Deletions: 1,
				Hunks: []gitdiff.Hunk{{OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 2, Lines: []gitdiff.Line{{Op: gitdiff.Add, New: 1, Text: "x"}}}},
			},
			{
				NewPath: "src/main.go", Status: gitdiff.Added, Additions: 10,
				Hunks: []gitdiff.Hunk{{OldStart: 0, OldLines: 0, NewStart: 1, NewLines: 1, Lines: []gitdiff.Line{{Op: gitdiff.Add, New: 1, Text: "package main"}}}},
			},
		},
	}
	f.hub.prDraft[s.ID] = session.PRDraft{
		Title: "Add feature", Body: "Details", CommitMessage: "feat: add", Base: "main", Branch: "mobius/" + s.ID, Files: 2, Additions: 12, Deletions: 1, Generated: true,
	}
	f.hub.commits[s.ID] = []session.GitCommit{{Hash: "abc1234", Subject: "init", RelativeTime: "1m ago", Base: true}}

	// Events pagination with cursor.
	rec := f.do("GET", "/api/v1/sessions/"+s.ID+"/events?after=1&limit=10", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /events status=%d body=%s", rec.Code, rec.Body.String())
	}
	var page sessionhttp.SessionEventPage
	_ = decodeData(rec.Body.Bytes(), &page)
	if len(page.Events) != 1 || page.Events[0].Seq != 2 || page.LatestSeq != 2 || page.HasMore {
		t.Fatalf("unexpected events page: %+v", page)
	}

	// Send message, cancel, reply permission.
	rec = f.do("POST", "/api/v1/sessions/"+s.ID+"/turns", `{"text":"run tests"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /messages status=%d", rec.Code)
	}
	var turn sessionhttp.SessionTurn
	if err := decodeData(rec.Body.Bytes(), &turn); err != nil || turn.ID == "" {
		t.Fatal("missing turn ID")
	}
	rec = f.do("POST", "/api/v1/sessions/"+s.ID+"/turns/"+turn.ID+"/cancel", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST /cancel status=%d", rec.Code)
	}
	rec = f.do("PATCH", "/api/v1/sessions/"+s.ID+"/permissions/perm-1", `{"option_id":"allow_once"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST /permissions status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = f.do("PATCH", "/api/v1/sessions/"+s.ID+"/permissions/perm-1", `{"option_id":"allow_once"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on resolved permission, got %d", rec.Code)
	}

	// Changes with include_hunks=false.
	rec = f.do("GET", "/api/v1/sessions/"+s.ID+"/workspace/changes?include_hunks=false", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /changes status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ch sessionhttp.SessionChanges
	_ = decodeData(rec.Body.Bytes(), &ch)
	if ch.FileCount != 2 || len(ch.Files) != 2 || ch.Files[0].Path != "src/main.go" || ch.Files[0].Hunks != nil {
		t.Fatalf("unexpected changes summary: %+v", ch)
	}
	if ch.Files[1].HiddenReason == nil {
		t.Fatalf("expected go.sum to have hidden_reason")
	}

	// Changes filtered by path returns matching totals.
	rec = f.do("GET", "/api/v1/sessions/"+s.ID+"/workspace/changes?path=src/main.go", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /changes?path status=%d body=%s", rec.Code, rec.Body.String())
	}
	var filtered sessionhttp.SessionChanges
	_ = decodeData(rec.Body.Bytes(), &filtered)
	if filtered.FileCount != 1 || filtered.Additions != 10 || filtered.Deletions != 0 || len(filtered.Files) != 1 {
		t.Fatalf("unexpected filtered changes: %+v", filtered)
	}

	// PR view, draft, submit, push (including empty body), sync, metrics.
	if rec = f.do("GET", "/api/v1/sessions/"+s.ID+"/git/pull-request", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /pull-request status=%d", rec.Code)
	}
	if rec = f.do("POST", "/api/v1/sessions/"+s.ID+"/git/pull-request/draft", ""); rec.Code != http.StatusOK {
		t.Fatalf("POST /pull-request/draft status=%d", rec.Code)
	}
	if rec = f.do("POST", "/api/v1/sessions/"+s.ID+"/git/pull-request", `{"title":"My PR"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("POST /pull-request status=%d", rec.Code)
	}
	if rec = f.do("POST", "/api/v1/sessions/"+s.ID+"/git/pull-request/sync", ""); rec.Code != http.StatusOK {
		t.Fatalf("POST /pull-request/sync status=%d", rec.Code)
	}
	if rec = f.do("POST", "/api/v1/sessions/"+s.ID+"/git/push", `{"commit_message":"wip"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("POST /push status=%d", rec.Code)
	}
	// Chunked empty body (ContentLength == -1) must succeed on POST /push.
	chunkedPush := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+s.ID+"/git/push", strings.NewReader(""))
	chunkedPush.ContentLength = -1
	chunkedPush.Header.Set("Authorization", "Bearer "+f.token)
	pushRec := httptest.NewRecorder()
	f.handler.ServeHTTP(pushRec, chunkedPush)
	if pushRec.Code != http.StatusAccepted {
		t.Fatalf("chunked empty POST /push status=%d body=%s", pushRec.Code, pushRec.Body.String())
	}
	rec = f.do("GET", "/api/v1/sessions/"+s.ID+"/metrics", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status=%d body=%s", rec.Code, rec.Body.String())
	}
	var m sessionhttp.SessionMetrics
	_ = decodeData(rec.Body.Bytes(), &m)
	if len(m.Timestamps) != 1 || m.MemLimitBytes != 512<<20 {
		t.Fatalf("unexpected metrics: %+v", m)
	}
}

func TestSessionStreamWebSocket(t *testing.T) {
	f := newSessionsFixture(t)
	s, _ := f.hub.Create(context.Background(), session.CreateRequest{
		ProjectID: f.project.ID, OwnerID: f.ownerID, ProfileID: "prof-gpt4",
	})
	f.hub.items[s.ID].Status = session.Ready
	f.hub.events[s.ID] = []session.Event{
		{Seq: 1, Type: session.EventUserMessage, ItemID: "u1", Text: "hi", Time: time.Now().UTC()},
	}

	wsURL := "ws" + strings.TrimPrefix(f.server.URL, "http") + "/api/v1/sessions/" + s.ID + "/stream?after=0"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Test first-frame auth (no Authorization header).
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()

	if err := wsjson.Write(ctx, conn, map[string]string{"type": "auth", "token": f.token}); err != nil {
		t.Fatalf("send auth frame: %v", err)
	}

	// Expect initial snapshot frame.
	var frame sessionhttp.SessionStreamFrame
	if err := wsjson.Read(ctx, conn, &frame); err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if frame.Frame != sessionhttp.Snapshot || frame.Session == nil || frame.Session.Id != s.ID {
		t.Fatalf("unexpected snapshot: %+v", frame)
	}

	// Expect replayed persisted event seq=1.
	frame = sessionhttp.SessionStreamFrame{}
	if err := wsjson.Read(ctx, conn, &frame); err != nil {
		t.Fatalf("read replay event: %v", err)
	}
	if frame.Frame != sessionhttp.Event || frame.Event == nil || frame.Event.Seq != 1 {
		t.Fatalf("unexpected replay frame: %+v", frame)
	}

	// Emit two rapid deltas and then a persisted final event: deltas must coalesce and flush before event.
	f.hub.emit(s.ID, session.Event{Type: session.EventAgentMessage, ItemID: "a1", Text: "hel", Delta: true, Time: time.Now().UTC()})
	f.hub.emit(s.ID, session.Event{Type: session.EventAgentMessage, ItemID: "a1", Text: "lo", Delta: true, Time: time.Now().UTC()})
	f.hub.emit(s.ID, session.Event{Seq: 2, Type: session.EventAgentMessage, ItemID: "a1", Text: "hello", Time: time.Now().UTC()})

	frame = sessionhttp.SessionStreamFrame{}
	if err := wsjson.Read(ctx, conn, &frame); err != nil {
		t.Fatalf("read coalesced delta: %v", err)
	}
	if frame.Frame != sessionhttp.Delta || frame.Event == nil || frame.Event.Text == nil || *frame.Event.Text != "hello" {
		t.Fatalf("expected coalesced delta 'hello', got %+v", frame)
	}

	frame = sessionhttp.SessionStreamFrame{}
	if err := wsjson.Read(ctx, conn, &frame); err != nil {
		t.Fatalf("read final event: %v", err)
	}
	if frame.Frame != sessionhttp.Event || frame.Event == nil || frame.Event.Seq != 2 {
		t.Fatalf("expected persisted seq=2, got %+v", frame)
	}

	// Emit status_changed -> expect status frame.
	f.hub.emit(s.ID, session.Event{Type: session.EventStatusChanged, Transient: true, Text: string(session.Ready), Time: time.Now().UTC()})
	frame = sessionhttp.SessionStreamFrame{}
	if err := wsjson.Read(ctx, conn, &frame); err != nil {
		t.Fatalf("read status frame: %v", err)
	}
	if frame.Frame != sessionhttp.Status || frame.Session == nil {
		t.Fatalf("expected status frame, got %+v", frame)
	}

	// Closing subscriber channel simulates slow consumer -> expect 4009 resync_required.
	f.hub.closeSubs(s.ID)
	err = wsjson.Read(ctx, conn, &frame)
	if websocket.CloseStatus(err) != websocket.StatusCode(4009) {
		t.Fatalf("expected close 4009, got %v (status %d)", err, websocket.CloseStatus(err))
	}

	// 2. Test header auth failure -> HTTP 401.
	_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer bad-token"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad bearer token, got err=%v resp=%+v", err, resp)
	}
}

func TestSessionHarness(t *testing.T) {
	f := newSessionsFixture(t)
	if _, err := f.llm.SaveAPIKey(t.Context(), f.ownerID, llm.APIKeyInput{
		ID: "conn-anthropic", Provider: "anthropic", Key: "sk-ant-test",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.llm.SaveProfile(t.Context(), f.ownerID, llm.Profile{
		ID: "prof-claude", Name: "Claude", ConnectionID: "conn-anthropic", Model: "claude-sonnet-5-5",
	}); err != nil {
		t.Fatal(err)
	}
	warm := 0.7
	if err := f.llm.SaveProfile(t.Context(), f.ownerID, llm.Profile{
		ID: "prof-warm", Name: "Warm", ConnectionID: "conn-openai", Model: "gpt-4o", Temperature: &warm,
	}); err != nil {
		t.Fatal(err)
	}

	// Profiles list the harnesses that can run them.
	var profiles llmhttp.LLMProfileList
	if err := decodeData(f.do("GET", "/api/v1/profiles", "").Body.Bytes(), &profiles); err != nil {
		t.Fatal(err)
	}
	want := map[string][]httpkit.SessionHarness{
		"prof-gpt4":   {httpkit.Opencode, httpkit.Codex},
		"prof-claude": {httpkit.Opencode, httpkit.Claude},
		"prof-warm":   {httpkit.Opencode},
	}
	for _, p := range profiles.Profiles {
		if w, ok := want[p.Id]; ok && !slices.Equal(p.Harnesses, w) {
			t.Fatalf("%s harnesses = %v, want %v", p.Id, p.Harnesses, w)
		}
	}

	project := `"project_id":"` + f.project.ID + `"`
	for _, test := range []struct{ body, field string }{
		{`{` + project + `,"harness":"unknown"}`, "harness"},
		{`{` + project + `,"harness":"codex","approval":"ask"}`, "approval"},
		{`{` + project + `,"harness":"codex","profile_id":"prof-warm"}`, "profile_id"},
		{`{` + project + `,"harness":"claude","profile_id":"prof-gpt4"}`, "profile_id"},
	} {
		rec := f.do("POST", "/api/v1/sessions", test.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"`+test.field+`"`) {
			t.Fatalf("POST %s = %d %s, want 400 on %s", test.body, rec.Code, rec.Body.String(), test.field)
		}
	}

	rec := f.do("POST", "/api/v1/sessions", `{`+project+`,"harness":"codex"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST codex = %d %s", rec.Code, rec.Body.String())
	}
	var created sessionhttp.Session
	_ = decodeData(rec.Body.Bytes(), &created)
	if created.Harness != httpkit.Codex || created.ProfileId == nil || *created.ProfileId != "prof-gpt4" {
		t.Fatalf("created = %+v", created)
	}

	// The harness cannot change, and a Codex session refuses what Codex cannot run.
	for _, body := range []string{`{"harness":"opencode"}`, `{"approval":"ask"}`, `{"profile_id":"prof-warm"}`} {
		if rec := f.do("PATCH", "/api/v1/sessions/"+created.Id, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("PATCH %s = %d %s, want 400", body, rec.Code, rec.Body.String())
		}
	}

	// Claude Code runs Anthropic profiles and accepts ask approval.
	rec = f.do("POST", "/api/v1/sessions", `{`+project+`,"harness":"claude","approval":"ask"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST claude = %d %s", rec.Code, rec.Body.String())
	}
	_ = decodeData(rec.Body.Bytes(), &created)
	if created.Harness != httpkit.Claude || created.ProfileId == nil || *created.ProfileId != "prof-claude" || created.Approval != sessionhttp.SessionApprovalAsk {
		t.Fatalf("claude created = %+v", created)
	}

	// Sessions that name no harness run the account's default.
	f.hub.harness = session.HarnessCodex
	rec = f.do("POST", "/api/v1/sessions", `{`+project+`}`)
	_ = decodeData(rec.Body.Bytes(), &created)
	if rec.Code != http.StatusCreated || created.Harness != httpkit.Codex {
		t.Fatalf("POST default = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAccountPreferences(t *testing.T) {
	f := newSessionsFixture(t)

	var prefs identityhttp.AccountPreferences
	rec := f.do("GET", "/api/v1/account/preferences", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET preferences = %d %s", rec.Code, rec.Body.String())
	}
	if err := decodeData(rec.Body.Bytes(), &prefs); err != nil || prefs.DefaultHarness != httpkit.Opencode || prefs.DefaultProfileId == nil || *prefs.DefaultProfileId != "prof-gpt4" {
		t.Fatalf("default preferences = %+v, %v", prefs, err)
	}
	for _, body := range []string{`{"default_harness":"unknown"}`, `{"default_harness":"codex","extra":1}`, `{"default_profile_id":"../bad"}`} {
		if rec := f.do("PATCH", "/api/v1/account/preferences", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("PATCH preferences %s = %d %s, want 400", body, rec.Code, rec.Body.String())
		}
	}
	if rec := f.do("PATCH", "/api/v1/account/preferences", `{"default_profile_id":"missing"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("PATCH missing profile = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if w := f.do("PATCH", "/api/v1/account/preferences", `{"default_harness":"claude","default_profile_id":"prof-mini"}`); w.Code != 400 || f.hub.harness == "claude" {
		t.Fatal("mixed preferences must fail before writing")
	}
	if w := f.do("PATCH", "/api/v1/account/preferences", `{"default_harness":"claude"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	rec = f.do("PATCH", "/api/v1/account/preferences", `{"default_profile_id":"prof-mini"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH preferences = %d %s", rec.Code, rec.Body.String())
	}
	_ = decodeData(rec.Body.Bytes(), &prefs)
	if prefs.DefaultHarness != httpkit.Claude || prefs.DefaultProfileId == nil || *prefs.DefaultProfileId != "prof-mini" {
		t.Fatalf("saved preferences = %+v", prefs)
	}
	var profiles llmhttp.LLMProfileList
	_ = decodeData(f.do("GET", "/api/v1/profiles", "").Body.Bytes(), &profiles)
	for _, p := range profiles.Profiles {
		if p.IsDefault != (p.Id == "prof-mini") {
			t.Fatalf("%s is_default = %v after setting prof-mini", p.Id, p.IsDefault)
		}
	}

	req := httptest.NewRequest("PATCH", "/api/v1/account/preferences", strings.NewReader(`{"default_harness":"codex"}`))
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("PATCH preferences without token = %d, want 401", rec.Code)
	}
}

func TestModelStarAndMissingSelection(t *testing.T) {
	f := newSessionsFixture(t)
	if rec := f.do("PATCH", "/api/v1/profiles/prof-mini", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatal(rec.Code)
	}
	for _, starred := range []bool{true, false} {
		body := `{"starred":false}`
		if starred {
			body = `{"starred":true}`
		}
		rec := f.do("PATCH", "/api/v1/profiles/prof-mini", body)
		if rec.Code != http.StatusOK {
			t.Fatal(rec.Code, rec.Body.String())
		}
		var updated llmhttp.LLMProfile
		if err := decodeData(rec.Body.Bytes(), &updated); err != nil || updated.Id != "prof-mini" || updated.Starred != starred {
			t.Fatalf("updated profile = %+v, err = %v", updated, err)
		}
		var list llmhttp.LLMProfileList
		if err := decodeData(f.do("GET", "/api/v1/profiles", "").Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(list.Profiles, func(p llmhttp.LLMProfile) bool { return p.Id == "prof-mini" && p.Starred == starred }) {
			t.Fatal(list)
		}
	}
	var created sessionhttp.Session
	rec := f.do("POST", "/api/v1/sessions", `{"project_id":"`+f.project.ID+`"}`)
	if err := decodeData(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	f.hub.items[created.Id].ProfileID = ""
	f.hub.items[created.Id].Status = session.Ready
	path := "/api/v1/sessions/" + created.Id
	if rec := f.do("GET", path, ""); !strings.Contains(rec.Body.String(), `"profile_id":null`) {
		t.Fatal(rec.Body.String())
	}
	if rec := f.do("POST", path+"/turns", `{"text":"hey"}`); rec.Code != http.StatusConflict {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if rec := f.do("PATCH", path, `{"profile_id":"prof-mini"}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body.String())
	}
}

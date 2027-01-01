package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/api"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"go.uber.org/zap"
)

func doAuthedJSON(t *testing.T, handler http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "http://localhost:8080"+path, &buf)
	req.RemoteAddr = "127.0.0.1:43210"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestOnboardingStateAndCompletion(t *testing.T) {
	f := newProjectFixture(t)

	rec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/onboarding/state", f.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/onboarding/state got %d: %s", rec.Code, rec.Body.String())
	}
	var state api.OnboardingState
	if err := json.NewDecoder(rec.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	if !state.Initialized {
		t.Fatalf("expected initialized=true, got %+v", state)
	}
	if len(state.GitProviders) == 0 || len(state.LlmProviders) == 0 {
		t.Fatalf("expected provider catalogs, got git=%d llm=%d", len(state.GitProviders), len(state.LlmProviders))
	}

	completeRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/onboarding/complete", f.token, nil)
	if completeRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/onboarding/complete got %d: %s", completeRec.Code, completeRec.Body.String())
	}
	var after api.OnboardingState
	if err := json.NewDecoder(completeRec.Body).Decode(&after); err != nil {
		t.Fatal(err)
	}
	if !after.Completed || after.CurrentStep != api.OnboardingStateCurrentStepDone {
		t.Fatalf("expected completed=true step=done, got %+v", after)
	}
}

func TestDevicesAndPairingCodeAPI(t *testing.T) {
	f := newProjectFixture(t)

	listRec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/devices", f.token, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/devices got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed api.DeviceList
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Devices) != 1 || !listed.Devices[0].Current {
		t.Fatalf("unexpected devices: %+v", listed.Devices)
	}
	deviceID := listed.Devices[0].Id.String()

	if rec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/devices?filter", f.token, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/devices?filter got %d: %s", rec.Code, rec.Body.String())
	}

	renameRec := doAuthedJSON(t, f.router, http.MethodPatch, "/api/v1/devices/"+deviceID, f.token, map[string]string{"name": "Work MacBook"})
	if renameRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/v1/devices/%s got %d: %s", deviceID, renameRec.Code, renameRec.Body.String())
	}
	var renamed api.Device
	if err := json.NewDecoder(renameRec.Body).Decode(&renamed); err != nil {
		t.Fatal(err)
	}
	if renamed.Name != "Work MacBook" || !renamed.CustomName {
		t.Fatalf("unexpected renamed device: %+v", renamed)
	}

	pairRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/pairing-code", f.token, map[string]bool{"rotate": true})
	if pairRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/auth/pairing-code got %d: %s", pairRec.Code, pairRec.Body.String())
	}
	var paired api.PairingCodeResponse
	if err := json.NewDecoder(pairRec.Body).Decode(&paired); err != nil {
		t.Fatal(err)
	}
	if paired.Code == "" || paired.PairUri == "" || paired.ServerUrl == "" {
		t.Fatalf("incomplete pairing code response: %+v", paired)
	}
}

func TestPasswordRecoveryAPI(t *testing.T) {
	f := newProjectFixture(t)

	// Remote plain HTTP must be rejected with 403 https_required.
	badReq := httptest.NewRequest(http.MethodPost, "http://mobius.example.com/api/v1/auth/recovery/verify", bytes.NewBufferString(`{"secret_token":"nope"}`))
	badReq.RemoteAddr = "203.0.113.10:50000"
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	f.router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("insecure recovery verify got %d, want 403", badRec.Code)
	}

	// Wrong secret on localhost gets 401.
	wrongRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/recovery/verify", "", map[string]string{"secret_token": "wrong"})
	if wrongRec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong secret got %d, want 401", wrongRec.Code)
	}

	// Valid secret issues a ticket and resets the password.
	secret := base64.StdEncoding.EncodeToString(make([]byte, 32))
	okRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/recovery/verify", "", map[string]string{"secret_token": secret})
	if okRec.Code != http.StatusOK {
		t.Fatalf("valid secret got %d: %s", okRec.Code, okRec.Body.String())
	}
	var ticket api.RecoveryTicket
	if err := json.NewDecoder(okRec.Body).Decode(&ticket); err != nil {
		t.Fatal(err)
	}
	if ticket.RecoveryToken == "" || ticket.ExpiresIn <= 0 {
		t.Fatalf("unexpected recovery ticket: %+v", ticket)
	}

	resetRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/auth/recovery/reset", "", map[string]string{
		"recovery_token":        ticket.RecoveryToken,
		"password":              "new-secure-password-123",
		"password_confirmation": "new-secure-password-123",
	})
	if resetRec.Code != http.StatusNoContent {
		t.Fatalf("reset password got %d: %s", resetRec.Code, resetRec.Body.String())
	}
}

type stubGitConnections struct {
	connections map[gitprovider.Kind]gitprovider.Connection
}

func (s *stubGitConnections) Providers() []gitprovider.Provider {
	return []gitprovider.Provider{gitprovider.NewGitHub(nil)}
}

func (s *stubGitConnections) SupportsCustomHost(kind gitprovider.Kind) bool {
	return kind != gitprovider.GitHub
}

func (s *stubGitConnections) Connections(_ context.Context, _ uuid.UUID) ([]gitprovider.Connection, error) {
	out := make([]gitprovider.Connection, 0, len(s.connections))
	for _, c := range s.connections {
		out = append(out, c)
	}
	return out, nil
}

func (s *stubGitConnections) ConnectWithHost(_ context.Context, _ uuid.UUID, kind gitprovider.Kind, _ string, host string) (gitprovider.Connection, error) {
	if host == "" {
		host = "github.com"
	}
	c := gitprovider.Connection{
		Provider:     kind,
		ProviderName: "GitHub",
		Login:        "octocat",
		Host:         host,
		TokenHint:    "ghp_…1234",
		Status:       gitprovider.StatusVerified,
		Default:      len(s.connections) == 0,
		UpdatedAt:    time.Now().UTC(),
	}
	s.connections[kind] = c
	return c, nil
}

func (s *stubGitConnections) SetDefaultProvider(_ context.Context, _ uuid.UUID, kind gitprovider.Kind) error {
	c, ok := s.connections[kind]
	if !ok {
		return gitprovider.ErrNotConnected
	}
	c.Default = true
	s.connections[kind] = c
	return nil
}

func (s *stubGitConnections) Disconnect(_ context.Context, _ uuid.UUID, kind gitprovider.Kind) error {
	if _, ok := s.connections[kind]; !ok {
		return gitprovider.ErrNotConnected
	}
	delete(s.connections, kind)
	return nil
}

func TestGitConnectionRoutes(t *testing.T) {
	stub := &stubGitConnections{connections: map[gitprovider.Kind]gitprovider.Connection{}}
	r := chi.NewRouter()
	owner := uuid.New()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			p := identity.Principal{User: identity.Account{ID: owner, Role: "admin", IsActive: true}, Session: uuid.New()}
			next.ServeHTTP(w, middleware.With(req, p))
		})
	})
	group := api.NewSpec().Authenticated(r)
	api.GitConnectionRoutes(group, group, group, stub, zap.NewNop().Sugar())

	putRec := doAuthedJSON(t, r, http.MethodPut, "/api/v1/connections/git/github", "", map[string]string{"token": "ghp_test_token"})
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT git connection got %d: %s", putRec.Code, putRec.Body.String())
	}
	var conn api.GitConnection
	if err := json.NewDecoder(putRec.Body).Decode(&conn); err != nil {
		t.Fatal(err)
	}
	if conn.Provider != "github" || conn.Login == nil || *conn.Login != "octocat" {
		t.Fatalf("unexpected git connection: %+v", conn)
	}

	listRec := doAuthedJSON(t, r, http.MethodGet, "/api/v1/connections/git", "", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET git connections got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed api.GitConnectionList
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Connections) != 1 || len(listed.Providers) == 0 {
		t.Fatalf("unexpected git connection list: %+v", listed)
	}

	delRec := doAuthedJSON(t, r, http.MethodDelete, "/api/v1/connections/git/github", "", nil)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE git connection got %d: %s", delRec.Code, delRec.Body.String())
	}
}

type stubHarnessManager struct {
	statuses map[string]harness.Status
}

func (s *stubHarnessManager) Statuses() map[string]harness.Status { return s.statuses }
func (s *stubHarnessManager) Update(kind string) error {
	st, ok := s.statuses[kind]
	if !ok {
		return harness.ErrUnknown
	}
	st.Updating = true
	s.statuses[kind] = st
	return nil
}
func (s *stubHarnessManager) UsePrevious(_ context.Context, kind string) error {
	st, ok := s.statuses[kind]
	if !ok {
		return harness.ErrUnknown
	}
	if !st.CanRevert {
		return harness.ErrNoPrevious
	}
	st.Version = st.Previous
	st.CanRevert = false
	s.statuses[kind] = st
	return nil
}
func (s *stubHarnessManager) SetAutoUpdate(_ context.Context, kind string, on bool) error {
	st, ok := s.statuses[kind]
	if !ok {
		return harness.ErrUnknown
	}
	st.AutoUpdate = on
	s.statuses[kind] = st
	return nil
}

func TestHarnessRoutes(t *testing.T) {
	mgr := &stubHarnessManager{
		statuses: map[string]harness.Status{
			session.HarnessCodex: {
				Version:    "1.2.0",
				Previous:   "1.1.0",
				CanRevert:  true,
				AutoUpdate: true,
			},
		},
	}
	r := chi.NewRouter()
	owner := uuid.New()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			p := identity.Principal{User: identity.Account{ID: owner, Role: "admin", IsActive: true}, Session: uuid.New()}
			next.ServeHTTP(w, middleware.With(req, p))
		})
	})
	group := api.NewSpec().Authenticated(r)
	api.HarnessRoutes(group, group, mgr, nil, zap.NewNop().Sugar())

	listRec := doAuthedJSON(t, r, http.MethodGet, "/api/v1/harnesses", "", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/harnesses got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed api.HarnessList
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Harnesses) != 1 || listed.Harnesses[0].Version != "1.2.0" {
		t.Fatalf("unexpected harnesses: %+v", listed)
	}

	patchRec := doAuthedJSON(t, r, http.MethodPatch, "/api/v1/harnesses/codex", "", map[string]bool{"auto_update": false})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH harness got %d: %s", patchRec.Code, patchRec.Body.String())
	}
	if mgr.statuses[session.HarnessCodex].AutoUpdate {
		t.Fatal("expected auto_update=false")
	}

	updRec := doAuthedJSON(t, r, http.MethodPost, "/api/v1/harnesses/codex/update", "", nil)
	if updRec.Code != http.StatusAccepted {
		t.Fatalf("POST harness update got %d: %s", updRec.Code, updRec.Body.String())
	}

	revRec := doAuthedJSON(t, r, http.MethodPost, "/api/v1/harnesses/codex/revert", "", nil)
	if revRec.Code != http.StatusOK {
		t.Fatalf("POST harness revert got %d: %s", revRec.Code, revRec.Body.String())
	}
	if mgr.statuses[session.HarnessCodex].Version != "1.1.0" {
		t.Fatalf("expected reverted version 1.1.0, got %s", mgr.statuses[session.HarnessCodex].Version)
	}
}

func TestSignInWebPlatformHeaderClassifiesWebDevice(t *testing.T) {
	f := newProjectFixture(t)

	body, err := json.Marshal(map[string]string{
		"email":    "admin@example.org",
		"password": "correct horse battery staple",
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/auth/signin", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:43210"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Client-Platform", "web")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/auth/signin got %d: %s", rec.Code, rec.Body.String())
	}
	var tokens api.TokenPair
	if err := json.NewDecoder(rec.Body).Decode(&tokens); err != nil {
		t.Fatal(err)
	}

	listRec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/devices?filter=web", tokens.AccessToken, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/devices?filter=web got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed api.DeviceList
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	var foundCurrent bool
	for _, dev := range listed.Devices {
		if dev.Current && dev.Kind == api.DeviceKindWeb {
			foundCurrent = true
			break
		}
	}
	if !foundCurrent {
		t.Fatalf("expected current session to be classified as web device, got %+v", listed.Devices)
	}
}

func TestSessionListLifecycleFiltersSortsAndCounts(t *testing.T) {
	f := newSessionsFixture(t)
	now := time.Now().UTC()

	alpha := &session.Session{
		ID: "s11111111111", ProjectID: f.project.ID, OwnerID: f.ownerID,
		Title: "Zebra task", Status: session.Ready,
		CreatedAt: now.Add(-3 * time.Hour), UpdatedAt: now.Add(-1 * time.Hour),
	}
	beta := &session.Session{
		ID: "s22222222222", ProjectID: f.project.ID, OwnerID: f.ownerID,
		Title: "Alpha task", Status: session.Starting,
		CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour),
	}
	gamma := &session.Session{
		ID: "s33333333333", ProjectID: f.project.ID, OwnerID: f.ownerID,
		Title: "Failed task", Status: session.Failed,
		StarredAt: now,
		CreatedAt: now.Add(-1 * time.Hour), UpdatedAt: now.Add(-3 * time.Hour),
	}
	f.hub.items[alpha.ID] = alpha
	f.hub.items[beta.ID] = beta
	f.hub.items[gamma.ID] = gamma
	f.hub.running[alpha.ID] = true

	// Query matching project name should return all 3 sessions with counts.
	rec := f.do(http.MethodGet, "/api/v1/sessions?query=mobius&sort=title", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions?query=mobius got %d: %s", rec.Code, rec.Body.String())
	}
	var all api.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&all); err != nil {
		t.Fatal(err)
	}
	if all.Total == nil || *all.Total != 3 || len(all.Sessions) != 3 {
		t.Fatalf("expected 3 sessions, got total=%v len=%d", all.Total, len(all.Sessions))
	}
	if all.Sessions[0].Title != "Alpha task" || all.Sessions[1].Title != "Failed task" || all.Sessions[2].Title != "Zebra task" {
		t.Fatalf("expected alphabetical title sort, got %q, %q, %q", all.Sessions[0].Title, all.Sessions[1].Title, all.Sessions[2].Title)
	}
	if all.Counts == nil || all.Counts.All != 3 || all.Counts.Running != 1 || all.Counts.Starting != 1 || all.Counts.Failed != 1 || all.Counts.Idle != 0 {
		t.Fatalf("unexpected counts: %+v", all.Counts)
	}

	// Filter by running keeps only alpha while preserving counts across all lifecycles.
	rec = f.do(http.MethodGet, "/api/v1/sessions?filter=running", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions?filter=running got %d: %s", rec.Code, rec.Body.String())
	}
	var running api.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&running); err != nil {
		t.Fatal(err)
	}
	if len(running.Sessions) != 1 || running.Sessions[0].Id != alpha.ID {
		t.Fatalf("expected only alpha in running filter, got %+v", running.Sessions)
	}
	if running.Total == nil || *running.Total != 1 || running.Counts == nil || running.Counts.All != 3 {
		t.Fatalf("expected total=1 and counts.all=3, got total=%v counts=%+v", running.Total, running.Counts)
	}

	// Filter by starred returns only gamma.
	rec = f.do(http.MethodGet, "/api/v1/sessions?filter=starred", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions?filter=starred got %d: %s", rec.Code, rec.Body.String())
	}
	var starred api.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&starred); err != nil {
		t.Fatal(err)
	}
	if len(starred.Sessions) != 1 || starred.Sessions[0].Id != gamma.ID {
		t.Fatalf("expected only gamma in starred filter, got %+v", starred.Sessions)
	}

	// Cursor pagination under title sort works cleanly.
	rec = f.do(http.MethodGet, "/api/v1/sessions?sort=title&limit=2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET page 1 got %d: %s", rec.Code, rec.Body.String())
	}
	var page1 api.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&page1); err != nil {
		t.Fatal(err)
	}
	if len(page1.Sessions) != 2 || page1.NextCursor == nil {
		t.Fatalf("expected 2 items and next_cursor, got len=%d cursor=%v", len(page1.Sessions), page1.NextCursor)
	}
	rec = f.do(http.MethodGet, "/api/v1/sessions?sort=title&limit=2&cursor="+*page1.NextCursor, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET page 2 got %d: %s", rec.Code, rec.Body.String())
	}
	var page2 api.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&page2); err != nil {
		t.Fatal(err)
	}
	if len(page2.Sessions) != 1 || page2.Sessions[0].Id != alpha.ID || page2.NextCursor != nil {
		t.Fatalf("expected final item alpha with nil cursor, got %+v", page2)
	}
}

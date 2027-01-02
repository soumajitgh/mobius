package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const sessionsPath = "/api/v1/sessions"

// lifecycleEnv is an app whose owner has a project and two profiles that run
// different models on one Anthropic connection.
type lifecycleEnv struct {
	*harness.App
	owner         uuid.UUID
	authed        *harness.Client
	token         string // authed's access token, for WebSockets
	profile       llm.Profile
	secondProfile llm.Profile
	project       projecthttp.Project
}

func newLifecycleEnv(t *testing.T) lifecycleEnv {
	t.Helper()
	app := harness.New(t)
	app.LLMValidator.SetValidateFunc(func(_ context.Context, provider, _ string) ([]string, error) {
		if provider == "openai" {
			return []string{"gpt-5"}, nil
		}
		return []string{"claude-sonnet-4-5", "claude-opus-4-5"}, nil
	})
	owner, tokens, authed := app.BootstrapAndLogin(t)
	env := lifecycleEnv{App: app, owner: owner.Id, authed: authed, token: tokens.AccessToken}
	// The connection comes with starter profiles. Own ones make the default and the models certain.
	connection := app.SeedLLMProfile(t, owner.Id).ConnectionID
	env.profile = llm.Profile{ID: "first-model", Name: "First model", ConnectionID: connection, Model: "claude-sonnet-4-5"}
	env.secondProfile = llm.Profile{ID: "second-model", Name: "Second model", ConnectionID: connection, Model: "claude-opus-4-5"}
	for _, p := range []llm.Profile{env.profile, env.secondProfile} {
		if err := app.LLM.SaveProfile(t.Context(), owner.Id, p); err != nil {
			t.Fatalf("save profile %s: %v", p.ID, err)
		}
	}
	if err := app.LLM.SetDefaultProfile(t.Context(), owner.Id, env.profile.ID); err != nil {
		t.Fatalf("choose default profile: %v", err)
	}
	env.project = app.CreateProject(t, authed, "lifecycle")
	return env
}

// create creates a session in the env's project and waits for its start.
func (e lifecycleEnv) create(t *testing.T, in sessionhttp.CreateSessionInput) sessionhttp.Session {
	t.Helper()
	in.ProjectId = e.project.Id
	return e.CreateSession(t, e.authed, in)
}

func (e lifecycleEnv) get(t *testing.T, id string) sessionhttp.Session {
	t.Helper()
	return harness.Decode[sessionhttp.Session](t, e.authed.Get(t, sessionsPath+"/"+id), http.StatusOK)
}

// transcript returns the stored events without spending the read limit.
func (e lifecycleEnv) transcript(t *testing.T, id string) []session.Event {
	t.Helper()
	got, err := e.Sessions.Transcript(t.Context(), id)
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	return got.Events
}

// count returns how many rows of table match where.
func (e lifecycleEnv) count(t *testing.T, table, where string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := e.DB.WithContext(t.Context()).Table(table).Where(where, args...).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// holdTurns makes turns wait until they are cancelled or the host is stopped.
func (e lifecycleEnv) holdTurns() (started <-chan struct{}) {
	running := make(chan struct{}, 16)
	e.Runner.SetTurn(func(turn *harness.Turn) error {
		running <- struct{}{}
		if err := turn.WaitCancel(); err != nil {
			return err
		}
		turn.End("cancelled")
		return nil
	})
	return running
}

func TestSessionCreateWithDefaults(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	env.Runner.SetReady(func(_ protocol.StartRequest, ready *protocol.Event) {
		ready.Harness = "OpenCode 7.7.7"
		ready.PromptCapabilities = &protocol.PromptCapabilities{Image: true, EmbeddedContext: true}
	})

	resp := env.authed.Post(t, sessionsPath, sessionhttp.CreateSessionInput{ProjectId: env.project.Id})
	created := harness.Decode[sessionhttp.Session](t, resp, http.StatusCreated)
	resp.ExpectHeader(t, "Location", sessionsPath+"/"+created.Id)
	if created.Lifecycle != sessionhttp.SessionLifecycleStarting || created.StartedAt != nil || created.HarnessVersion != "" {
		t.Fatalf("created session = %s, want one that is still starting", resp.Body)
	}

	env.WaitSessionSettled(t, created.Id)
	got := env.get(t, created.Id)
	if got.ProjectId != env.project.Id || got.ProjectName == nil || *got.ProjectName != "lifecycle" ||
		got.Title != session.DefaultTitle || got.Approval != sessionhttp.SessionApprovalAuto || got.Harness != httpkit.Opencode ||
		got.ProfileId == nil || *got.ProfileId != env.profile.ID || got.Branch != "mobius/session/"+created.Id || got.Starred {
		t.Fatalf("session settings = %+v", got)
	}
	if got.Lifecycle != sessionhttp.SessionLifecycleLive || got.HarnessVersion != "OpenCode 7.7.7" || got.StartedAt == nil || got.LastError != "" {
		t.Fatalf("session state = %+v, want a live host", got)
	}
	if want := (sessionhttp.SessionPromptCapabilities{Image: true, EmbeddedContext: true}); *got.PromptCapabilities != want {
		t.Fatalf("prompt capabilities = %+v, want %+v", *got.PromptCapabilities, want)
	}

	start := env.Runner.WaitForRequest(t, created.Id)
	if start.Harness != protocol.HarnessOpenCode || start.Model != "anthropic/"+env.profile.Model || start.Key != "sk-ant-integration-test-key" {
		t.Fatalf("start request = harness %q, model %q", start.Harness, start.Model)
	}
	if strings.Contains(string(start.Config), start.Key) {
		t.Fatal("the harness configuration contains the API key")
	}

	// The session has its own clone, on its own branch.
	head, err := os.ReadFile(filepath.Join(env.Workspace.SessionWorkspace(env.project.Id, created.Id), ".git", "HEAD"))
	if err != nil || strings.TrimSpace(string(head)) != "ref: refs/heads/"+got.Branch {
		t.Fatalf("workspace HEAD = %q, %v", head, err)
	}
	if n := env.count(t, "project_sessions", "id = ? AND owner_id = ? AND status = 'ready' AND harness_session_id = 'ses_test_1'",
		created.Id, env.owner.String()); n != 1 {
		t.Fatalf("stored ready sessions = %d, want 1", n)
	}
}

func TestSessionCreateWithExplicitSettings(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{
		Harness: new(httpkit.Claude), ProfileId: &env.secondProfile.ID, Approval: new(sessionhttp.SessionApprovalAsk),
	})
	if s.Harness != httpkit.Claude || s.Approval != sessionhttp.SessionApprovalAsk || *s.ProfileId != env.secondProfile.ID {
		t.Fatalf("session = %+v", s)
	}
	// Claude Code asks before acting in its default mode.
	start := env.Runner.WaitForRequest(t, s.Id)
	if start.Harness != protocol.HarnessClaude || start.Model != env.secondProfile.Model || start.Agent != "default" {
		t.Fatalf("start request = harness %q, model %q, agent %q", start.Harness, start.Model, start.Agent)
	}

	// Codex cannot run the account's default profile, so it gets the first one it can.
	if _, err := env.LLM.SaveAPIKey(t.Context(), env.owner, llm.APIKeyInput{
		ID: "openai-test", Name: "OpenAI Test", Provider: "openai", Key: "sk-openai-integration-test-key",
	}); err != nil {
		t.Fatalf("save OpenAI key: %v", err)
	}
	s = env.create(t, sessionhttp.CreateSessionInput{Harness: new(httpkit.Codex)})
	if start := env.Runner.WaitForRequest(t, s.Id); start.Harness != protocol.HarnessCodex || start.Model != "gpt-5" {
		t.Fatalf("start request = harness %q, model %q, want Codex on gpt-5", start.Harness, start.Model)
	}
}

func TestSessionCreateRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	body := func(fields map[string]any) map[string]any {
		out := map[string]any{"project_id": env.project.Id}
		for k, v := range fields {
			out[k] = v
		}
		return out
	}
	for _, tc := range []struct {
		name   string
		body   map[string]any
		fields map[string]string
	}{
		{"no project", map[string]any{}, map[string]string{"project_id": "invalid"}},
		{"malformed project", map[string]any{"project_id": "Not-An-ID"}, map[string]string{"project_id": "invalid"}},
		{
			"every invalid field is reported",
			map[string]any{"project_id": "x", "approval": "never", "harness": "vim"},
			map[string]string{"project_id": "invalid", "approval": "invalid", "harness": "invalid"},
		},
		{"unknown profile", body(map[string]any{"profile_id": "missing"}), map[string]string{"profile_id": "invalid"}},
		{
			"profile the harness cannot run",
			body(map[string]any{"harness": "codex", "profile_id": env.profile.ID}),
			map[string]string{"profile_id": "invalid"},
		},
		{
			"approval the harness cannot run",
			body(map[string]any{"harness": "codex", "approval": "ask"}),
			map[string]string{"approval": "invalid"},
		},
		{"unknown field", body(map[string]any{"title": "Mine"}), map[string]string{"body": "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env.authed.Post(t, sessionsPath, tc.body).ExpectInvalid(t, tc.fields)
		})
	}
	env.authed.Post(t, sessionsPath, map[string]any{"project_id": "abcdefghijkl"}).ExpectProblem(t, http.StatusNotFound, "not_found")

	// Codex has no profile to fall back to.
	env.authed.Post(t, sessionsPath, body(map[string]any{"harness": "codex"})).ExpectProblem(t, http.StatusConflict, "profile_required")

	if n := env.count(t, "project_sessions", "1 = 1"); n != 0 || len(env.Runner.Requests()) != 0 {
		t.Fatalf("rejected requests stored %d sessions and started %d hosts", n, len(env.Runner.Requests()))
	}
}

func TestSessionFailedStartCanBeRetried(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	env.Runner.SetScript(func(_ context.Context, _ protocol.StartRequest, out *json.Encoder) (int, error) {
		return 1, out.Encode(protocol.Event{Type: protocol.EventError, Error: "the API key was refused"})
	})
	s := env.create(t, sessionhttp.CreateSessionInput{})
	if s.Lifecycle != sessionhttp.SessionLifecycleFailed || s.LastError != "The harness could not start: the API key was refused" || s.StartedAt != nil {
		t.Fatalf("session = %+v, want a failed start", s)
	}

	// A session that never started takes no messages or uploads.
	env.authed.Post(t, sessionsPath+"/"+s.Id+"/turns", map[string]any{"text": "hi"}).
		ExpectProblem(t, http.StatusServiceUnavailable, "session_not_ready")
	uploadAttachment(t, env.authed, s.Id, "a.png", testPNG(t, 1, 1)).ExpectProblem(t, http.StatusServiceUnavailable, "session_not_ready")
	if events := env.transcript(t, s.Id); len(events) != 0 {
		t.Fatalf("transcript = %+v, want it empty", events)
	}

	retry := func() sessionhttp.Session {
		t.Helper()
		resp := env.authed.Put(t, sessionsPath+"/"+s.Id+"/runtime", nil)
		resp.ExpectStatus(t, http.StatusAccepted).ExpectHeader(t, "Location", sessionsPath+"/"+s.Id)
		env.WaitSessionSettled(t, s.Id)
		return env.get(t, s.Id)
	}

	// Each retry replaces the last error with the new one.
	env.Runner.SetScript(nil)
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.New("docker is down"), "The sandbox could not run the harness. Check that Docker is running and try again."},
		{sandbox.ErrNoBaseImage, "The sandbox image " + sandbox.BaseImageTag + " is missing. Build it with make sandbox-base, or pull it with make sandbox-base-pull."},
	} {
		env.Runner.SetEnsureError(tc.err)
		if got := retry(); got.Lifecycle != sessionhttp.SessionLifecycleFailed || got.LastError != tc.want {
			t.Fatalf("session = %+v, want error %q", got, tc.want)
		}
	}

	env.Runner.SetEnsureError(nil)
	if got := retry(); got.Lifecycle != sessionhttp.SessionLifecycleLive || got.LastError != "" || got.StartedAt == nil {
		t.Fatalf("session = %+v, want it live", got)
	}
	if got := env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "hi")); got != "completed" {
		t.Fatalf("turn after the retry = %s", got)
	}
}

func TestSessionRuntimeStopsAndRestarts(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	runtime := sessionsPath + "/" + s.Id + "/runtime"
	env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "first"))
	before := env.transcript(t, s.Id)
	note := filepath.Join(env.Workspace.SessionWorkspace(env.project.Id, s.Id), "note.txt")
	if err := os.WriteFile(note, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Starting a live session changes nothing.
	env.authed.Put(t, runtime, nil).ExpectStatus(t, http.StatusAccepted)
	if n := len(env.Runner.Requests()); n != 1 {
		t.Fatalf("hosts started = %d, want 1", n)
	}

	env.authed.Delete(t, runtime).ExpectStatus(t, http.StatusNoContent)
	if env.Runner.Running(s.Id) || !slices.Equal(env.Runner.StoppedSessions(), []string{s.Id}) {
		t.Fatalf("host running = %t, stopped containers = %v", env.Runner.Running(s.Id), env.Runner.StoppedSessions())
	}
	if got := env.get(t, s.Id); got.Lifecycle != sessionhttp.SessionLifecycleIdle {
		t.Fatalf("lifecycle = %s, want idle", got.Lifecycle)
	}
	if _, err := os.Stat(note); err != nil || len(env.transcript(t, s.Id)) != len(before) {
		t.Fatalf("stopping the runtime lost the workspace or the transcript: %v", err)
	}

	env.authed.Put(t, runtime, nil).ExpectStatus(t, http.StatusAccepted)
	env.WaitSessionSettled(t, s.Id)
	if got := env.get(t, s.Id); got.Lifecycle != sessionhttp.SessionLifecycleLive || len(env.Runner.Requests()) != 2 {
		t.Fatalf("lifecycle = %s after %d starts, want live after 2", got.Lifecycle, len(env.Runner.Requests()))
	}

	// A message to a stopped session starts its host by itself.
	env.authed.Delete(t, runtime).ExpectStatus(t, http.StatusNoContent)
	if got := env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "second")); got != "completed" || len(env.Runner.Requests()) != 3 {
		t.Fatalf("turn = %s after %d starts, want completed after 3", got, len(env.Runner.Requests()))
	}
	if _, err := os.Stat(note); err != nil {
		t.Fatalf("restarting replaced the workspace: %v", err)
	}
}

func TestSessionStartRunsRepositorySetup(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	workspace := env.Workspace.SessionWorkspace(env.project.Id, s.Id)
	if err := os.MkdirAll(filepath.Join(workspace, ".mobius"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mise.toml", ".mobius/setup.sh"} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte("# test"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// restart starts the session again. The two scripts exit with these codes.
	restart := func(toolchain, setup int) (got sessionhttp.Session, ran []string) {
		t.Helper()
		commands := make(chan string, 8)
		env.Runner.SetCommandFunc(func(_ context.Context, call harness.ExecCall, _ io.Reader, _, stderr io.Writer) (int, error) {
			name, code := "setup", setup
			if strings.Contains(call.Argv[len(call.Argv)-1], "mise install") {
				name, code = "toolchain", toolchain
			}
			commands <- name
			if code == 1 {
				_, _ = io.WriteString(stderr, name+" broke\n")
			}
			return code, nil
		})
		env.authed.Delete(t, sessionsPath+"/"+s.Id+"/runtime").ExpectStatus(t, http.StatusNoContent)
		env.authed.Put(t, sessionsPath+"/"+s.Id+"/runtime", nil).ExpectStatus(t, http.StatusAccepted)
		env.WaitSessionSettled(t, s.Id)
		close(commands)
		for name := range commands {
			ran = append(ran, name)
		}
		return env.get(t, s.Id), ran
	}

	if got, ran := restart(0, 0); got.Lifecycle != sessionhttp.SessionLifecycleLive || !slices.Equal(ran, []string{"toolchain", "setup"}) {
		t.Fatalf("session = %+v after %q, want the toolchain before the setup script", got, ran)
	}
	for _, tc := range []struct {
		toolchain, setup int
		want             string
	}{
		{1, 0, "The toolchain install (mise install) exited with code 1: toolchain broke"},
		{2, 0, "The toolchain install (mise install) exited with code 2."},
		{127, 0, "The sandbox image has no mise, so it cannot install the toolchain the repository pins. Rebuild it with make sandbox-base, and rebuild any project image FROM it."},
		{0, 1, "The session setup script (.mobius/setup.sh) exited with code 1: setup broke"},
		{0, 2, "The session setup script (.mobius/setup.sh) exited with code 2."},
	} {
		if got, _ := restart(tc.toolchain, tc.setup); got.Lifecycle != sessionhttp.SessionLifecycleFailed || got.LastError != tc.want {
			t.Errorf("exit codes %d and %d: lifecycle %s, error %q, want %q", tc.toolchain, tc.setup, got.Lifecycle, got.LastError, tc.want)
		}
	}
	if n := len(env.Runner.Requests()); n != 2 {
		t.Fatalf("hosts started = %d, want none after a failed setup", n)
	}
}

func TestSessionStartingIsBusy(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	held, release := env.Runner.HoldStarts(t)
	created := harness.Decode[sessionhttp.Session](t,
		env.authed.Post(t, sessionsPath, sessionhttp.CreateSessionInput{ProjectId: env.project.Id}), http.StatusCreated)
	harness.Receive(t, "the host to start", held)
	path := sessionsPath + "/" + created.Id

	env.authed.Put(t, path+"/runtime", nil).ExpectProblem(t, http.StatusConflict, "session_busy")
	env.authed.Delete(t, path+"/runtime").ExpectProblem(t, http.StatusConflict, "session_busy")
	env.authed.Patch(t, path, map[string]any{"profile_id": env.secondProfile.ID}).ExpectProblem(t, http.StatusConflict, "session_busy")
	env.authed.Post(t, path+"/turns", map[string]any{"text": "hi"}).ExpectProblem(t, http.StatusServiceUnavailable, "session_not_ready")

	// A new title survives the end of the start, which writes the same row.
	env.authed.Patch(t, path, map[string]any{"title": "Named early"}).ExpectStatus(t, http.StatusOK)
	release()
	env.WaitSessionSettled(t, created.Id)
	got := env.get(t, created.Id)
	if got.Title != "Named early" || got.Lifecycle != sessionhttp.SessionLifecycleLive || *got.ProfileId != env.profile.ID {
		t.Fatalf("session = %+v", got)
	}
}

func TestSessionDeleteRemovesEverything(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	kept := env.create(t, sessionhttp.CreateSessionInput{})
	uploadAttachment(t, env.authed, s.Id, "a.png", testPNG(t, 1, 1)).ExpectStatus(t, http.StatusCreated)
	env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, kept.Id, "stay"))
	started := env.holdTurns()
	env.SendTurn(t, env.authed, s.Id, "work")
	harness.Receive(t, "the turn to start", started)

	env.authed.Delete(t, sessionsPath+"/"+s.Id).ExpectStatus(t, http.StatusNoContent)
	if env.Runner.Running(s.Id) || !slices.Equal(env.Runner.RemovedSessions(), []string{s.Id}) {
		t.Fatalf("host running = %t, removed containers = %v", env.Runner.Running(s.Id), env.Runner.RemovedSessions())
	}
	for _, dir := range []string{env.Workspace.SessionWorkspace(env.project.Id, s.Id), env.Workspace.SessionState(env.project.Id, s.Id)} {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still exists: %v", dir, err)
		}
	}
	for table, column := range map[string]string{"project_sessions": "id", "session_events": "session_id", "session_attachments": "session_id"} {
		if n := env.count(t, table, column+" = ?", s.Id); n != 0 {
			t.Errorf("%s keeps %d rows of the deleted session", table, n)
		}
	}
	env.authed.Get(t, sessionsPath+"/"+s.Id).ExpectProblem(t, http.StatusNotFound, "not_found")
	env.authed.Delete(t, sessionsPath+"/"+s.Id).ExpectProblem(t, http.StatusNotFound, "not_found")

	// Other sessions of the project are untouched.
	if got := env.get(t, kept.Id); got.Lifecycle != sessionhttp.SessionLifecycleLive || len(env.transcript(t, kept.Id)) == 0 {
		t.Fatalf("other session = %+v", got)
	}
}

func TestSessionDeleteWhileStarting(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	held, release := env.Runner.HoldStarts(t)
	s := harness.Decode[sessionhttp.Session](t,
		env.authed.Post(t, sessionsPath, sessionhttp.CreateSessionInput{ProjectId: env.project.Id}), http.StatusCreated)
	harness.Receive(t, "the host to start", held)

	// The delete waits for the start, so the start cannot bring the session back.
	deleted := harness.Concurrently(t,
		func() *harness.Response { return env.authed.Delete(t, sessionsPath+"/"+s.Id) },
		func() *harness.Response { release(); return nil },
	)[0]
	deleted.ExpectStatus(t, http.StatusNoContent)
	if env.Runner.Running(s.Id) || env.count(t, "project_sessions", "id = ?", s.Id) != 0 {
		t.Fatal("the session outlived its deletion")
	}
	if _, err := os.Stat(env.Workspace.SessionWorkspace(env.project.Id, s.Id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("workspace still exists: %v", err)
	}
}

// sessionRequests sends one request to every endpoint of one session.
func sessionRequests(t *testing.T, client *harness.Client, id string) []*harness.Response {
	t.Helper()
	path := sessionsPath + "/" + id
	return []*harness.Response{
		client.Get(t, path),
		client.Patch(t, path, map[string]any{"title": "x"}),
		client.Delete(t, path),
		client.Put(t, path+"/runtime", nil),
		client.Delete(t, path+"/runtime"),
		client.Get(t, path+"/events"),
		client.Post(t, path+"/turns", map[string]any{"text": "hi"}),
		client.Get(t, path+"/turns/abcdefghijkl"),
		client.Post(t, path+"/turns/abcdefghijkl/cancel", nil),
		client.Patch(t, path+"/permissions/p", map[string]any{"option_id": "allow"}),
		client.Get(t, path+"/commands"),
		uploadAttachment(t, client, id, "a.png", testPNG(t, 1, 1)),
		client.Get(t, path+"/attachments/abcdefghijkl"),
	}
}

func TestSessionEndpointsReportUnknownSessions(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	for _, id := range []string{"abcdefghijkl", "Not-An-ID"} {
		for _, resp := range sessionRequests(t, authed, id) {
			resp.ExpectProblem(t, http.StatusNotFound, "not_found")
		}
	}
}

func TestSessionEndpointsRequireAuth(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	for _, client := range []*harness.Client{env.Client(), env.Client().WithBearer("not-a-valid-jwt")} {
		client.Get(t, sessionsPath).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
		client.Post(t, sessionsPath, sessionhttp.CreateSessionInput{ProjectId: env.project.Id}).
			ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
		for _, resp := range sessionRequests(t, client, s.Id) {
			resp.ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
		}
	}
	if got := env.get(t, s.Id); got.Title != s.Title || got.Lifecycle != sessionhttp.SessionLifecycleLive {
		t.Fatalf("unauthenticated requests changed the session: %+v", got)
	}
}

func TestSessionStorageFailures(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	path := sessionsPath + "/" + s.Id

	// An upload that cannot be recorded leaves no file behind.
	env.FailInserts(t, "session_attachments")
	uploadAttachment(t, env.authed, s.Id, "a.png", testPNG(t, 1, 1)).ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	files, err := filepath.Glob(filepath.Join(env.Workspace.SessionState(env.project.Id, s.Id), protocol.AttachmentDir, "*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("failed upload left files %v, %v", files, err)
	}

	// A profile change and its transcript event are saved together or not at all.
	env.FailInserts(t, "session_events")
	env.authed.Patch(t, path, map[string]any{"profile_id": env.secondProfile.ID, "title": "Half applied"}).
		ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	if got := env.get(t, s.Id); *got.ProfileId != env.profile.ID || got.Title != s.Title || got.Lifecycle != sessionhttp.SessionLifecycleLive {
		t.Fatalf("session = %+v, want it unchanged", got)
	}
	// A message that cannot be recorded is not sent, and does not block the session.
	env.authed.Post(t, path+"/turns", map[string]any{"text": "hi"}).ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	if env.Sessions.Running(s.Id) || len(env.Runner.Commands(s.Id, protocol.CommandPrompt)) != 0 {
		t.Fatal("an unrecorded message started a turn")
	}

	env.BreakTable(t, "session_events")
	env.authed.Get(t, path+"/events").ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	env.authed.Get(t, path+"/turns/abcdefghijkl").ExpectProblem(t, http.StatusInternalServerError, "internal_error")
}

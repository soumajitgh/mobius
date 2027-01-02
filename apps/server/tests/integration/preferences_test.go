package integration_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	taskhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/task/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const preferencesPath = "/api/v1/account/preferences"

// expectPreferences checks that resp and a following read both return want.
func expectPreferences(t *testing.T, client *harness.Client, resp *harness.Response, want identityhttp.AccountPreferences) {
	t.Helper()
	for _, r := range []*harness.Response{resp, client.Get(t, preferencesPath)} {
		var got identityhttp.AccountPreferences
		r.ExpectStatus(t, http.StatusOK).DecodeData(t, &got)
		if !reflect.DeepEqual(got, want) {
			wantJSON, _ := json.Marshal(want)
			t.Fatalf("%s %s = %s, want %s", r.Method, r.Path, r.Body, wantJSON)
		}
	}
}

// seedSecondProfile saves another profile on the connection SeedLLMProfile made.
func seedSecondProfile(t *testing.T, app *harness.App, owner uuid.UUID, first llm.Profile) llm.Profile {
	t.Helper()
	second := llm.Profile{ID: "second-profile", Name: "Second", ConnectionID: first.ConnectionID, Model: first.Model}
	if err := app.LLM.SaveProfile(t.Context(), owner, second); err != nil {
		t.Fatalf("save second LLM profile: %v", err)
	}
	return second
}

func TestPreferencesDefaults(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithGitProviders(harness.NewFakeGitProvider()))
	owner, _, authed := app.BootstrapAndLogin(t)

	want := identityhttp.AccountPreferences{DefaultHarness: httpkit.Opencode, TaskMode: httpkit.TaskModeAuto}
	expectPreferences(t, authed, authed.Get(t, preferencesPath), want)

	// The first profile and a sole Git connection become defaults by themselves.
	profile := app.SeedLLMProfile(t, owner.Id)
	conn := app.SeedGitConnection(t, owner.Id, "ada")
	want.DefaultProfileId, want.DefaultGitConnectionID = &profile.ID, &conn.ID
	expectPreferences(t, authed, authed.Get(t, preferencesPath), want)

	// With a second connection there is no default until the owner picks one.
	app.SeedGitConnection(t, owner.Id, "ada-work")
	want.DefaultGitConnectionID = nil
	expectPreferences(t, authed, authed.Get(t, preferencesPath), want)
}

func TestPreferencesPartialUpdatesPersist(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithGitProviders(harness.NewFakeGitProvider()))
	owner, _, authed := app.BootstrapAndLogin(t)
	first := app.SeedLLMProfile(t, owner.Id)
	second := seedSecondProfile(t, app, owner.Id, first)
	personal := app.SeedGitConnection(t, owner.Id, "ada")
	work := app.SeedGitConnection(t, owner.Id, "ada-work")

	// Each patch changes only the fields it names.
	want := identityhttp.AccountPreferences{
		DefaultHarness: httpkit.Opencode, TaskMode: httpkit.TaskModeAuto, DefaultProfileId: &first.ID,
	}
	patch := func(in identityhttp.UpdateAccountPreferencesInput) {
		t.Helper()
		expectPreferences(t, authed, authed.Patch(t, preferencesPath, in), want)
	}
	patch(identityhttp.UpdateAccountPreferencesInput{})
	want.DefaultHarness = httpkit.Claude
	patch(identityhttp.UpdateAccountPreferencesInput{DefaultHarness: new(httpkit.Claude)})
	want.TaskMode = httpkit.TaskModePaused
	patch(identityhttp.UpdateAccountPreferencesInput{TaskMode: new(httpkit.TaskModePaused)})
	want.DefaultProfileId = &second.ID
	patch(identityhttp.UpdateAccountPreferencesInput{DefaultProfileId: &second.ID})
	want.DefaultGitConnectionID = &personal.ID
	patch(identityhttp.UpdateAccountPreferencesInput{DefaultGitConnectionID: &personal.ID})

	// Harness, Git connection and task mode can change together.
	want.DefaultHarness, want.TaskMode, want.DefaultGitConnectionID = httpkit.Opencode, httpkit.TaskModeTwo, &work.ID
	patch(identityhttp.UpdateAccountPreferencesInput{
		DefaultHarness: new(httpkit.Opencode), TaskMode: new(httpkit.TaskModeTwo), DefaultGitConnectionID: &work.ID,
	})

	// Preferences belong to the account, so another sign-in reads the same values.
	creds := harness.DefaultOwner()
	_, other := app.Login(t, creds.Email, creds.Password)
	expectPreferences(t, other, other.Get(t, preferencesPath), want)
}

func TestPreferencesRejectedUpdatesChangeNothing(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithGitProviders(harness.NewFakeGitProvider()))
	owner, _, authed := app.BootstrapAndLogin(t)
	profile := app.SeedLLMProfile(t, owner.Id)
	conn := app.SeedGitConnection(t, owner.Id, "ada")

	// Start from stored values that differ from the defaults.
	want := identityhttp.AccountPreferences{
		DefaultHarness: httpkit.Claude, TaskMode: httpkit.TaskModeFour,
		DefaultProfileId: &profile.ID, DefaultGitConnectionID: &conn.ID,
	}
	expectPreferences(t, authed, authed.Patch(t, preferencesPath, identityhttp.UpdateAccountPreferencesInput{
		DefaultHarness: &want.DefaultHarness, TaskMode: &want.TaskMode, DefaultGitConnectionID: &conn.ID,
	}), want)

	for _, tc := range []struct {
		name   string
		body   any
		fields map[string]string
	}{
		{"unknown harness", map[string]any{"default_harness": "vim"}, map[string]string{"default_harness": "invalid"}},
		{"unknown task mode", map[string]any{"task_mode": "turbo"}, map[string]string{"task_mode": "invalid"}},
		{"malformed profile ID", map[string]any{"default_profile_id": "not valid!"}, map[string]string{"default_profile_id": "invalid"}},
		{"malformed Git connection ID", map[string]any{"default_git_connection_id": "Not Valid"}, map[string]string{"default_git_connection_id": "invalid"}},
		{
			"valid field next to an invalid one",
			map[string]any{"default_harness": "opencode", "task_mode": "turbo"},
			map[string]string{"task_mode": "invalid"},
		},
		{
			"every invalid field is reported",
			map[string]any{"default_harness": "vim", "task_mode": "turbo"},
			map[string]string{"default_harness": "invalid", "task_mode": "invalid"},
		},
		{
			"profile with another preference",
			map[string]any{"default_profile_id": profile.ID, "default_harness": "opencode"},
			map[string]string{"default_profile_id": "separate_request"},
		},
		// Approval policy is chosen per session, not stored as a preference.
		{"approval policy", map[string]any{"approval": "ask"}, map[string]string{"body": "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authed.Patch(t, preferencesPath, tc.body).ExpectInvalid(t, tc.fields)
			expectPreferences(t, authed, authed.Get(t, preferencesPath), want)
		})
	}

	// Well-formed IDs that name nothing are 404, alone or next to valid fields.
	for name, body := range map[string]map[string]any{
		"unknown profile":        {"default_profile_id": "missing-profile"},
		"unknown Git connection": {"default_git_connection_id": uuid.NewString()},
		"unknown Git connection with valid fields": {
			"default_git_connection_id": uuid.NewString(), "default_harness": "opencode", "task_mode": "one",
		},
	} {
		t.Run(name, func(t *testing.T) {
			authed.Patch(t, preferencesPath, body).ExpectProblem(t, http.StatusNotFound, "not_found")
			expectPreferences(t, authed, authed.Get(t, preferencesPath), want)
		})
	}
}

func TestPreferencesCombinedUpdateRollsBack(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	want := identityhttp.AccountPreferences{DefaultHarness: httpkit.Claude, TaskMode: httpkit.TaskModeAuto}
	expectPreferences(t, authed, authed.Patch(t, preferencesPath, identityhttp.UpdateAccountPreferencesInput{
		DefaultHarness: new(httpkit.Claude),
	}), want)

	// user_settings is written before task_settings, so a failure there must undo it.
	app.FailInserts(t, "task_settings")
	authed.Patch(t, preferencesPath, identityhttp.UpdateAccountPreferencesInput{
		DefaultHarness: new(httpkit.Opencode), TaskMode: new(httpkit.TaskModeOne),
	}).ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	expectPreferences(t, authed, authed.Get(t, preferencesPath), want)
}

func TestPreferencesApplyToNewWork(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithGitProviders(harness.NewFakeGitProvider()))
	owner, _, authed := app.BootstrapAndLogin(t)
	first := app.SeedLLMProfile(t, owner.Id)
	second := seedSecondProfile(t, app, owner.Id, first)
	project := app.CreateProject(t, authed, "defaults")

	createSession := func(in sessionhttp.CreateSessionInput, wantHarness httpkit.SessionHarness, wantProfile string) sessionhttp.Session {
		t.Helper()
		in.ProjectId = project.Id
		var s sessionhttp.Session
		authed.Post(t, "/api/v1/sessions", in).ExpectStatus(t, http.StatusCreated).DecodeData(t, &s)
		if s.Harness != wantHarness || s.ProfileId == nil || *s.ProfileId != wantProfile {
			t.Fatalf("session = %+v, want harness %s and profile %s", s, wantHarness, wantProfile)
		}
		return s
	}
	before := createSession(sessionhttp.CreateSessionInput{}, httpkit.Opencode, first.ID)

	authed.Patch(t, preferencesPath, identityhttp.UpdateAccountPreferencesInput{
		DefaultHarness: new(httpkit.Claude), TaskMode: new(httpkit.TaskModePaused),
	}).ExpectStatus(t, http.StatusOK)
	authed.Patch(t, preferencesPath, identityhttp.UpdateAccountPreferencesInput{
		DefaultProfileId: &second.ID,
	}).ExpectStatus(t, http.StatusOK)

	// New sessions use the defaults down to the runner, unless the request overrides them.
	after := createSession(sessionhttp.CreateSessionInput{}, httpkit.Claude, second.ID)
	if got := app.Runner.WaitForRequest(t, after.Id).Harness; got != string(httpkit.Claude) {
		t.Fatalf("runner harness = %q, want claude", got)
	}
	createSession(sessionhttp.CreateSessionInput{
		Harness: new(httpkit.Opencode), ProfileId: &first.ID,
	}, httpkit.Opencode, first.ID)

	// Existing sessions keep what they were created with.
	var reread sessionhttp.Session
	authed.Get(t, "/api/v1/sessions/"+before.Id).ExpectStatus(t, http.StatusOK).DecodeData(t, &reread)
	if reread.Harness != httpkit.Opencode || reread.ProfileId == nil || *reread.ProfileId != first.ID {
		t.Fatalf("existing session changed: %+v", reread)
	}

	// The task queue reads the same mode.
	var board taskhttp.TaskBoard
	authed.Get(t, "/api/v1/tasks/queue").ExpectStatus(t, http.StatusOK).DecodeData(t, &board)
	if board.Mode != httpkit.TaskModePaused {
		t.Fatalf("task queue mode = %q, want paused", board.Mode)
	}

	// The default Git connection settles which of two accounts a new project uses.
	app.SeedGitConnection(t, owner.Id, "ada")
	work := app.SeedGitConnection(t, owner.Id, "ada-work")
	// A map, because CreateProjectInput cannot encode an omitted git_connection_id.
	body := map[string]any{"repository_url": "https://github.com/octocat/hello-world"}
	authed.Post(t, "/api/v1/projects", body).ExpectProblem(t, http.StatusConflict, "git_connection_required")
	authed.Patch(t, preferencesPath, identityhttp.UpdateAccountPreferencesInput{
		DefaultGitConnectionID: &work.ID,
	}).ExpectStatus(t, http.StatusOK)
	var created projecthttp.Project
	authed.Post(t, "/api/v1/projects", body).ExpectStatus(t, http.StatusCreated).DecodeData(t, &created)
	if created.GitConnectionID == nil || *created.GitConnectionID != work.ID {
		t.Fatalf("project Git connection = %v, want %s", created.GitConnectionID, work.ID)
	}
}

func TestPreferencesRequireAuth(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.Client().Get(t, preferencesPath).ExpectProblem(t, http.StatusConflict, "onboarding_required")
	_, _, authed := app.BootstrapAndLogin(t)

	app.Client().Get(t, preferencesPath).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	app.Client().Patch(t, preferencesPath, identityhttp.UpdateAccountPreferencesInput{
		DefaultHarness: new(httpkit.Claude),
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	expectPreferences(t, authed, authed.Get(t, preferencesPath), identityhttp.AccountPreferences{
		DefaultHarness: httpkit.Opencode, TaskMode: httpkit.TaskModeAuto,
	})
}

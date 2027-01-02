package integration_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

// storedAccount is the account as SQLite holds it, across users and user_settings.
type storedAccount struct {
	Name           string
	Email          string
	GitAuthorName  string
	GitAuthorEmail string
}

func readStoredAccount(t *testing.T, app *harness.App, id uuid.UUID) storedAccount {
	t.Helper()
	var row storedAccount
	if err := app.DB.WithContext(t.Context()).Raw(`
		SELECT u.name, u.email,
			COALESCE(s.git_author_name, '') AS git_author_name,
			COALESCE(s.git_author_email, '') AS git_author_email
		FROM users u LEFT JOIN user_settings s ON s.owner_id = u.id
		WHERE u.id = ?`, id.String()).Scan(&row).Error; err != nil {
		t.Fatalf("read stored account: %v", err)
	}
	return row
}

func TestAccountProfileReadAndUpdate(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner := harness.DefaultOwner()
	bootstrapped, _, authed := app.BootstrapAndLogin(t)

	var account identityhttp.Account
	authed.Get(t, "/api/v1/account").ExpectStatus(t, http.StatusOK).DecodeData(t, &account)
	if account != bootstrapped {
		t.Fatalf("account = %+v, want %+v", account, bootstrapped)
	}
	if account.GitAuthorName != nil || account.GitAuthorEmail != nil {
		t.Fatalf("fresh account has Git author overrides: %+v", account)
	}

	// Values are trimmed and the email is normalized to lowercase.
	authed.Patch(t, "/api/v1/account", identityhttp.UpdateAccountInput{
		Name:  new("  Grace Hopper "),
		Email: new(" Grace.Hopper@Example.COM "),
	}).ExpectStatus(t, http.StatusOK).DecodeData(t, &account)
	if account.Name != "Grace Hopper" || account.Email != "grace.hopper@example.com" {
		t.Fatalf("updated account = %+v", account)
	}
	want := storedAccount{Name: "Grace Hopper", Email: "grace.hopper@example.com"}
	if got := readStoredAccount(t, app, account.Id); got != want {
		t.Fatalf("stored account = %+v, want %+v", got, want)
	}

	// An email change keeps the current session and moves sign-in to the new address.
	var reread identityhttp.Account
	authed.Get(t, "/api/v1/account").ExpectStatus(t, http.StatusOK).DecodeData(t, &reread)
	if reread != account {
		t.Fatalf("reread account = %+v, want %+v", reread, account)
	}
	app.Client().Post(t, "/api/v1/auth/login", identityhttp.LoginInput{
		Email: owner.Email, Password: owner.Password,
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	_, relogged := app.Login(t, "GRACE.HOPPER@example.com", owner.Password)
	relogged.Get(t, "/api/v1/account").ExpectStatus(t, http.StatusOK)

	// A patch without fields changes nothing.
	authed.Patch(t, "/api/v1/account", identityhttp.UpdateAccountInput{}).ExpectStatus(t, http.StatusOK)
	if got := readStoredAccount(t, app, account.Id); got != want {
		t.Fatalf("stored account after empty patch = %+v, want %+v", got, want)
	}
}

func TestAccountGitAuthorOverrides(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, authed, "git-author")

	// expectAuthor checks the identity that a new session's runner commits with.
	expectAuthor := func(name, email string) {
		t.Helper()
		var created sessionhttp.Session
		authed.Post(t, "/api/v1/sessions", sessionhttp.CreateSessionInput{ProjectId: project.Id}).
			ExpectStatus(t, http.StatusCreated).DecodeData(t, &created)
		user := app.Runner.WaitForRequest(t, created.Id).GitUser
		if user == nil || user.Name != name || user.Email != email {
			t.Fatalf("runner Git user = %+v, want %s <%s>", user, name, email)
		}
	}
	expectAuthor(owner.Name, owner.Email)

	// The two overrides update independently and leave the account itself alone.
	authed.Patch(t, "/api/v1/account", identityhttp.UpdateAccountInput{
		GitAuthorName: new("  Ada Commits "),
	}).ExpectStatus(t, http.StatusOK)
	var account identityhttp.Account
	authed.Patch(t, "/api/v1/account", identityhttp.UpdateAccountInput{
		GitAuthorEmail: new("Commits@Example.com"),
	}).ExpectStatus(t, http.StatusOK).DecodeData(t, &account)
	if account.GitAuthorName == nil || *account.GitAuthorName != "Ada Commits" ||
		account.GitAuthorEmail == nil || *account.GitAuthorEmail != "commits@example.com" {
		t.Fatalf("overrides missing from account: %+v", account)
	}
	want := storedAccount{
		Name: owner.Name, Email: owner.Email,
		GitAuthorName: "Ada Commits", GitAuthorEmail: "commits@example.com",
	}
	if got := readStoredAccount(t, app, owner.Id); got != want {
		t.Fatalf("stored account = %+v, want %+v", got, want)
	}
	expectAuthor("Ada Commits", "commits@example.com")

	// Empty strings revert to the account's own name and email.
	var reverted identityhttp.Account
	authed.Patch(t, "/api/v1/account", identityhttp.UpdateAccountInput{
		GitAuthorName: new(""), GitAuthorEmail: new(""),
	}).ExpectStatus(t, http.StatusOK).DecodeData(t, &reverted)
	if reverted.GitAuthorName != nil || reverted.GitAuthorEmail != nil {
		t.Fatalf("expected cleared overrides, got %+v", reverted)
	}
	expectAuthor(owner.Name, owner.Email)
}

func TestAccountUpdateValidation(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	before := readStoredAccount(t, app, owner.Id)

	for _, tc := range []struct {
		name   string
		body   any
		fields map[string]string
	}{
		{"short name", map[string]any{"name": " A "}, map[string]string{"name": "min"}},
		{"long name", map[string]any{"name": strings.Repeat("a", 101)}, map[string]string{"name": "max"}},
		{"control character in name", map[string]any{"name": "Ada\x07Lovelace"}, map[string]string{"name": "nocontrol"}},
		{"malformed email", map[string]any{"email": "not-an-email"}, map[string]string{"email": "email"}},
		{"empty email", map[string]any{"email": ""}, map[string]string{"email": "email"}},
		{"long Git author name", map[string]any{"git_author_name": strings.Repeat("a", 101)}, map[string]string{"git_author_name": "max"}},
		{"control character in Git author name", map[string]any{"git_author_name": "Ada\nLovelace"}, map[string]string{"git_author_name": "nocontrol"}},
		{"malformed Git author email", map[string]any{"git_author_email": "nope"}, map[string]string{"git_author_email": "email"}},
		{
			"every invalid field is reported and the valid one is not saved",
			map[string]any{"name": "A", "email": "nope", "git_author_name": "Valid Name"},
			map[string]string{"name": "min", "email": "email"},
		},
		{"password is not an account field", map[string]any{"password": "a new password"}, map[string]string{"body": "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authed.Patch(t, "/api/v1/account", tc.body).ExpectInvalid(t, tc.fields)
			if after := readStoredAccount(t, app, owner.Id); after != before {
				t.Fatalf("rejected update changed the account: %+v, want %+v", after, before)
			}
		})
	}
}

func TestAccountUpdateRollsBack(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	before := readStoredAccount(t, app, owner.Id)

	// The users row is written first, so a user_settings failure must undo it.
	app.FailInserts(t, "user_settings")
	authed.Patch(t, "/api/v1/account", identityhttp.UpdateAccountInput{
		Name: new("Grace Hopper"), GitAuthorName: new("Grace Commits"),
	}).ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	if after := readStoredAccount(t, app, owner.Id); after != before {
		t.Fatalf("failed update was partly saved: %+v, want %+v", after, before)
	}
}

// onboardingProgress flattens identityhttp.OnboardingState so tests can compare it.
type onboardingProgress struct {
	Step                 identityhttp.OnboardingStateCurrentStep
	Completed            bool
	GitDone, LLMDone     bool
	GitCount, LLMCount   int
	Initialized, Account bool
}

func progressOf(t *testing.T, resp *harness.Response) onboardingProgress {
	t.Helper()
	var s identityhttp.OnboardingState
	resp.ExpectStatus(t, http.StatusOK).DecodeData(t, &s)
	if s.Steps.Git.ConnectedCount == nil || s.Steps.Llm.ConnectedCount == nil {
		t.Fatalf("onboarding state has no connection counts: %s", resp.Body)
	}
	return onboardingProgress{
		Step: s.CurrentStep, Completed: s.Completed,
		GitDone: s.Steps.Git.Completed, GitCount: *s.Steps.Git.ConnectedCount,
		LLMDone: s.Steps.Llm.Completed, LLMCount: *s.Steps.Llm.ConnectedCount,
		Initialized: s.Initialized, Account: s.Steps.Account.Completed,
	}
}

func TestOnboardingTracksConnections(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithGitProviders(harness.NewFakeGitProvider()))
	owner, _, authed := app.BootstrapAndLogin(t)
	expect := func(want onboardingProgress) {
		t.Helper()
		want.Initialized, want.Account = true, true
		if got := progressOf(t, authed.Get(t, "/api/v1/account/onboarding")); got != want {
			t.Fatalf("onboarding = %+v, want %+v", got, want)
		}
	}

	expect(onboardingProgress{Step: identityhttp.OnboardingStateCurrentStepGit})

	// Connecting an LLM provider first completes its step but Git stays current.
	app.SeedLLMProfile(t, owner.Id)
	expect(onboardingProgress{Step: identityhttp.OnboardingStateCurrentStepGit, LLMDone: true, LLMCount: 1})

	// With both connected, the flow waits on the last step until it is completed.
	app.SeedGitConnection(t, owner.Id, "ada")
	app.SeedGitConnection(t, owner.Id, "ada-work")
	expect(onboardingProgress{
		Step:    identityhttp.OnboardingStateCurrentStepLlm,
		GitDone: true, GitCount: 2, LLMDone: true, LLMCount: 1,
	})
}

func TestOnboardingCompletionPersistsAndIsIdempotent(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.Client().Get(t, "/api/v1/account/onboarding").ExpectProblem(t, http.StatusConflict, "onboarding_required")
	app.Client().Post(t, "/api/v1/account/onboarding/complete", nil).ExpectProblem(t, http.StatusConflict, "onboarding_required")
	_, _, authed := app.BootstrapAndLogin(t)

	stored := func() bool {
		t.Helper()
		var completed bool
		if err := app.DB.WithContext(t.Context()).
			Raw("SELECT onboarding_completed FROM instance_state WHERE id = 1").Scan(&completed).Error; err != nil {
			t.Fatalf("read onboarding state: %v", err)
		}
		return completed
	}
	if stored() {
		t.Fatal("onboarding is completed right after setup")
	}

	// Skipping both providers completes their steps, while the counts stay honest.
	want := onboardingProgress{
		Step: identityhttp.OnboardingStateCurrentStepDone, Completed: true,
		GitDone: true, LLMDone: true, Initialized: true, Account: true,
	}
	for attempt := range 2 {
		if got := progressOf(t, authed.Post(t, "/api/v1/account/onboarding/complete", nil)); got != want {
			t.Fatalf("completion %d = %+v, want %+v", attempt+1, got, want)
		}
		// The service caches completion, so check the row as well as the API.
		if !stored() {
			t.Fatalf("completion %d was not stored", attempt+1)
		}
	}
	if got := progressOf(t, authed.Get(t, "/api/v1/account/onboarding")); got != want {
		t.Fatalf("onboarding after completion = %+v, want %+v", got, want)
	}
}

func TestAccountEndpointsRequireAuth(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.BootstrapOwner(t, harness.DefaultOwner())
	for _, client := range []*harness.Client{app.Client(), app.Client().WithBearer("not-a-valid-jwt")} {
		client.Get(t, "/api/v1/account").ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
		client.Patch(t, "/api/v1/account", map[string]any{"name": "Mallory"}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
		client.Get(t, "/api/v1/account/onboarding").ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
		client.Post(t, "/api/v1/account/onboarding/complete", nil).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	}
}

func TestAccountConcurrentGitAuthorUpdates(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)

	// Both overrides share a row, so neither request may write back the other's old value.
	for round := range 9 {
		name, email := fmt.Sprintf("Ada %d", round), fmt.Sprintf("ada-%d@example.com", round)
		for _, resp := range harness.Concurrently(t,
			func() *harness.Response {
				return authed.Patch(t, "/api/v1/account", identityhttp.UpdateAccountInput{GitAuthorName: &name})
			},
			func() *harness.Response {
				return authed.Patch(t, "/api/v1/account", identityhttp.UpdateAccountInput{GitAuthorEmail: &email})
			},
		) {
			resp.ExpectStatus(t, http.StatusOK)
		}
		if got := readStoredAccount(t, app, owner.Id); got.GitAuthorName != name || got.GitAuthorEmail != email {
			t.Fatalf("round %d lost an update: %+v, want %s <%s>", round, got, name, email)
		}
	}
}

func TestOnboardingReportsUnavailableServices(t *testing.T) {
	t.Parallel()

	for name, breakService := range map[string]func(*testing.T, *harness.App){
		"Git connections": func(t *testing.T, app *harness.App) { app.BreakTable(t, "git_connections") },
		"LLM connections": func(t *testing.T, app *harness.App) { app.CorruptLLMStore(t) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			app := harness.New(t)
			_, _, authed := app.BootstrapAndLogin(t)
			authed.Get(t, "/api/v1/account/onboarding").ExpectStatus(t, http.StatusOK)
			breakService(t, app)
			authed.Get(t, "/api/v1/account/onboarding").ExpectProblem(t, http.StatusServiceUnavailable, "unavailable")
		})
	}
}

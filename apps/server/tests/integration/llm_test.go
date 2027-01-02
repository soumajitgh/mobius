package integration_test

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	llmhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/llm/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const (
	profilesPath = "/api/v1/profiles"
	modelsPath   = "/api/v1/models"
)

func connectionModelsPath(provider, connection string) string {
	return "/api/v1/providers/" + provider + "/connections/" + connection + "/models"
}

func listLLMProfiles(t *testing.T, client *harness.Client) []llmhttp.LLMProfile {
	t.Helper()
	return harness.Decode[llmhttp.LLMProfileList](t, client.Get(t, profilesPath), http.StatusOK).Profiles
}

func getLLMProfile(t *testing.T, client *harness.Client, id string) llmhttp.LLMProfile {
	t.Helper()
	return harness.Decode[llmhttp.LLMProfile](t, client.Get(t, profilesPath+"/"+id), http.StatusOK)
}

func listLLMModels(t *testing.T, client *harness.Client, path string) []llmhttp.Model {
	t.Helper()
	return harness.Decode[llmhttp.ModelList](t, client.Get(t, path), http.StatusOK).Items
}

// llmModelNames writes each model as connection/model, in response order.
func llmModelNames(models []llmhttp.Model) []string {
	names := make([]string, 0, len(models))
	for _, m := range models {
		names = append(names, m.ConnectionID+"/"+m.Model)
	}
	return names
}

// storedLLMProfiles reads the owner's profiles from the encrypted file on disk.
func storedLLMProfiles(t *testing.T, app *harness.App, owner uuid.UUID) []llm.Profile {
	t.Helper()
	profiles, err := app.OpenLLMStore(t).ListProfiles(t.Context(), owner)
	if err != nil {
		t.Fatalf("read stored profiles: %v", err)
	}
	return profiles
}

// saveLLMProfile stores a profile directly, for settings the API cannot create.
func saveLLMProfile(t *testing.T, app *harness.App, owner uuid.UUID, p llm.Profile) llm.Profile {
	t.Helper()
	if err := app.LLM.SaveProfile(t.Context(), owner, p); err != nil {
		t.Fatalf("save profile %q: %v", p.ID, err)
	}
	return p
}

// storedSessionProfile reads the profile a session points at from SQLite.
func storedSessionProfile(t *testing.T, app *harness.App, sessionID string) string {
	t.Helper()
	var ids []string
	if err := app.DB.WithContext(t.Context()).
		Raw("SELECT profile_id FROM project_sessions WHERE id = ?", sessionID).Scan(&ids).Error; err != nil || len(ids) != 1 {
		t.Fatalf("read profile of session %s: %v, %v", sessionID, ids, err)
	}
	return ids[0]
}

func postTurn(t *testing.T, client *harness.Client, sessionID string) *harness.Response {
	t.Helper()
	return client.Post(t, "/api/v1/sessions/"+sessionID+"/turns", sessionhttp.SendMessageInput{Text: new("hello")})
}

func TestLLMStarterProfilesFollowConnection(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	if got := authed.Get(t, profilesPath).ExpectStatus(t, http.StatusOK).Body; !bytes.Contains(got, []byte(`"items":[]`)) {
		t.Fatalf("profiles without a connection = %s, want an empty list", got)
	}

	const key = "sk-starter-secret"
	catalogs := app.ScriptLLMCatalogs()
	catalogs.Set(key, "gpt-5.5", "gpt-5-nano", "text-embedding-3-large", "gpt-5-mini", "gpt-5")
	if res := app.SaveLLMKey(t, owner.Id, "openai", "work", key, false); res.CreatedProfiles != 3 {
		t.Fatalf("created %d starter profiles, want 3", res.CreatedProfiles)
	}

	// One starter per role, and the everyday model is the default.
	starters := listLLMProfiles(t, authed)
	var models []string
	for _, p := range starters {
		models = append(models, p.Model)
		want := llmhttp.LLMProfile{
			Id: p.Id, Name: p.Model, Model: p.Model, Provider: "openai",
			ConnectionId: "work", ConnectionName: new("Connection work"),
			Harnesses: []httpkit.SessionHarness{httpkit.Opencode, httpkit.Codex}, IsDefault: p.Model == "gpt-5-mini",
		}
		if !reflect.DeepEqual(p, want) {
			t.Fatalf("starter = %+v, want %+v", p, want)
		}
		if got := getLLMProfile(t, authed, p.Id); !reflect.DeepEqual(got, want) {
			t.Fatalf("starter by ID = %+v, want %+v", got, want)
		}
	}
	slices.Sort(models)
	if want := []string{"gpt-5-mini", "gpt-5-nano", "gpt-5.5"}; !slices.Equal(models, want) {
		t.Fatalf("starter models = %v, want %v", models, want)
	}

	// The file holds the key and profiles only encrypted, and only the server may read it.
	path := app.DataDir.LLMStorePath()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read LLM store file: %v", err)
	}
	if bytes.Contains(raw, []byte(key)) || bytes.Contains(raw, []byte("gpt-5")) {
		t.Fatal("LLM store file contains plain text")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat LLM store file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("LLM store file mode = %v, want 0600", info.Mode())
	}

	// A new key for the same connection does not bring deleted starters back.
	authed.Delete(t, profilesPath+"/"+starters[0].Id).ExpectStatus(t, http.StatusNoContent)
	catalogs.Set("sk-rotated", "gpt-5.5", "gpt-5-nano", "gpt-5-mini")
	app.SaveLLMKey(t, owner.Id, "openai", "work", "sk-rotated", true)
	if got := listLLMProfiles(t, authed); len(got) != 2 {
		t.Fatalf("profiles after key rotation = %+v, want the 2 remaining starters", got)
	}
}

func TestLLMProfileCreate(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	catalogs := app.ScriptLLMCatalogs()
	catalogs.Set("sk-work", "claude-sonnet-5-5", "claude-opus-5-5")
	app.SaveLLMKey(t, owner.Id, "anthropic", "work", "sk-work", false)
	starters := len(listLLMProfiles(t, authed))

	create := func(in llmhttp.CreateProfileInput, want llmhttp.LLMProfile) llmhttp.LLMProfile {
		t.Helper()
		resp := authed.Post(t, profilesPath, in)
		got := harness.Decode[llmhttp.LLMProfile](t, resp, http.StatusCreated)
		resp.ExpectHeader(t, "Location", profilesPath+"/"+got.Id)
		want.Id, want.Provider, want.ConnectionId, want.ConnectionName = got.Id, "anthropic", "work", new("Connection work")
		want.Harnesses = []httpkit.SessionHarness{httpkit.Opencode, httpkit.Claude}
		if got.Id == "" || !reflect.DeepEqual(got, want) {
			t.Fatalf("created = %+v, want %+v", got, want)
		}
		if reread := getLLMProfile(t, authed, got.Id); !reflect.DeepEqual(reread, want) {
			t.Fatalf("reread = %+v, want %+v", reread, want)
		}
		return got
	}

	// The name defaults to the model. Name and thinking level are trimmed.
	plain := create(llmhttp.CreateProfileInput{ConnectionID: "work", Model: "claude-opus-5-5"},
		llmhttp.LLMProfile{Name: "claude-opus-5-5", Model: "claude-opus-5-5"})
	named := create(llmhttp.CreateProfileInput{
		ConnectionID: "work", Model: "claude-opus-5-5", Name: new("  Deep work "), Thinking: new(" high "),
	}, llmhttp.LLMProfile{Name: "Deep work", Model: "claude-opus-5-5", Thinking: new("high")})

	// One model can have several profiles, and all of them are on disk.
	stored := storedLLMProfiles(t, app, owner.Id)
	for _, want := range []llm.Profile{
		{ID: plain.Id, Name: "claude-opus-5-5", ConnectionID: "work", Model: "claude-opus-5-5"},
		{ID: named.Id, Name: "Deep work", ConnectionID: "work", Model: "claude-opus-5-5", Thinking: "high"},
	} {
		if !slices.Contains(stored, want) {
			t.Fatalf("stored profiles = %+v, want %+v among them", stored, want)
		}
	}
	if len(stored) != starters+2 {
		t.Fatalf("stored %d profiles, want %d", len(stored), starters+2)
	}
}

func TestLLMProfileCreateRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	catalogs := app.ScriptLLMCatalogs()
	catalogs.Set("sk-work", "claude-sonnet-5-5", "claude-haiku-4-5", "claude-image-1")
	app.SaveLLMKey(t, owner.Id, "anthropic", "work", "sk-work", false)
	before := storedLLMProfiles(t, app, owner.Id)

	with := func(fields map[string]any) map[string]any {
		body := map[string]any{"connection_id": "work", "model": "claude-sonnet-5-5"}
		for k, v := range fields {
			body[k] = v
		}
		return body
	}
	for _, tc := range []struct {
		name  string
		body  any
		field string
	}{
		{"no fields", map[string]any{}, "body"},
		{"unknown field", with(map[string]any{"temperature": 1}), "body"},
		{"malformed connection ID", with(map[string]any{"connection_id": "not valid!"}), "body"},
		{"malformed model", with(map[string]any{"model": "claude sonnet"}), "body"},
		{"blank name", with(map[string]any{"name": "  "}), "body"},
		{"name over 128 characters", with(map[string]any{"name": strings.Repeat("a", 129)}), "body"},
		{"control character in name", with(map[string]any{"name": "a\tb"}), "body"},
		{"unknown thinking level", with(map[string]any{"thinking": "extreme"}), "body"},
		{"thinking level of another model", with(map[string]any{"thinking": "xhigh"}), "thinking"},
		{"thinking on a model without levels", with(map[string]any{"model": "claude-haiku-4-5", "thinking": "low"}), "thinking"},
		{"model the connection lacks", with(map[string]any{"model": "claude-opus-5-5"}), "model"},
		{"model that cannot chat", with(map[string]any{"model": "claude-image-1"}), "model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authed.Post(t, profilesPath, tc.body).ExpectInvalid(t, map[string]string{tc.field: "invalid"})
		})
	}
	authed.Post(t, profilesPath, with(map[string]any{"connection_id": "missing"})).
		ExpectProblem(t, http.StatusNotFound, "not_found")

	if got := storedLLMProfiles(t, app, owner.Id); !reflect.DeepEqual(got, before) {
		t.Fatalf("rejected requests changed the store: %+v, want %+v", got, before)
	}
}

func TestLLMProfilePatchChangesOnlyNamedFields(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.ScriptLLMCatalogs().Set("sk-work", "claude-sonnet-5-5")
	app.SaveLLMKey(t, owner.Id, "anthropic", "work", "sk-work", false)
	// Only OpenCode can run a profile that sets a temperature.
	stored := saveLLMProfile(t, app, owner.Id, llm.Profile{
		ID: "tuned", Name: "Tuned", ConnectionID: "work", Model: "claude-sonnet-5-5", Temperature: new(0.5),
	})
	want := getLLMProfile(t, authed, "tuned")
	if !slices.Equal(want.Harnesses, []httpkit.SessionHarness{httpkit.Opencode}) {
		t.Fatalf("harnesses with a temperature = %v, want opencode only", want.Harnesses)
	}

	patch := func(in llmhttp.UpdateLLMProfileInput) {
		t.Helper()
		got := harness.Decode[llmhttp.LLMProfile](t, authed.Patch(t, profilesPath+"/tuned", in), http.StatusOK)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("patched = %+v, want %+v", got, want)
		}
		if reread := getLLMProfile(t, authed, "tuned"); !reflect.DeepEqual(reread, want) {
			t.Fatalf("reread = %+v, want %+v", reread, want)
		}
		onDisk := storedLLMProfiles(t, app, owner.Id)
		i := slices.IndexFunc(onDisk, func(p llm.Profile) bool { return p.ID == "tuned" })
		if i < 0 || !reflect.DeepEqual(onDisk[i], stored) {
			t.Fatalf("stored profiles = %+v, want %+v among them", onDisk, stored)
		}
	}

	want.Name, stored.Name = "Renamed", "Renamed"
	patch(llmhttp.UpdateLLMProfileInput{Name: new("  Renamed ")})
	want.Starred, stored.Starred = true, true
	patch(llmhttp.UpdateLLMProfileInput{Starred: new(true)})

	// A thinking level replaces the temperature, which lets Claude Code run the profile.
	want.Thinking, stored.Thinking, stored.Temperature = new("high"), "high", nil
	want.Harnesses = []httpkit.SessionHarness{httpkit.Opencode, httpkit.Claude}
	patch(llmhttp.UpdateLLMProfileInput{Thinking: new(" high ")})

	// An empty level clears it, and all fields can change together.
	want.Thinking, stored.Thinking = nil, ""
	patch(llmhttp.UpdateLLMProfileInput{Thinking: new("")})
	want.Name, want.Starred, want.Thinking = "Final", false, new("low")
	stored.Name, stored.Starred, stored.Thinking = "Final", false, "low"
	patch(llmhttp.UpdateLLMProfileInput{Name: new("Final"), Starred: new(false), Thinking: new("low")})
}

func TestLLMProfilePatchRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.ScriptLLMCatalogs().Set("sk-work", "claude-sonnet-5-5")
	app.SaveLLMKey(t, owner.Id, "anthropic", "work", "sk-work", false)
	saveLLMProfile(t, app, owner.Id, llm.Profile{
		ID: "mine", Name: "Mine", ConnectionID: "work", Model: "claude-sonnet-5-5", Thinking: "low", Starred: true,
	})
	before := storedLLMProfiles(t, app, owner.Id)

	for _, tc := range []struct {
		name   string
		body   any
		reason string
	}{
		{"no fields", map[string]any{}, "required"},
		{"only null fields", map[string]any{"name": nil}, "required"},
		{"blank name", map[string]any{"name": " "}, "invalid"},
		{"name over 128 characters", map[string]any{"name": strings.Repeat("a", 129)}, "invalid"},
		{"unknown thinking level", map[string]any{"thinking": "extreme"}, "invalid"},
		{"thinking level of another model", map[string]any{"thinking": "xhigh"}, "invalid"},
		{"invalid field next to valid ones", map[string]any{"name": "New", "starred": false, "thinking": "extreme"}, "invalid"},
		{"model is fixed", map[string]any{"model": "claude-opus-5-5"}, "invalid"},
		{"wrong type", map[string]any{"starred": "yes"}, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authed.Patch(t, profilesPath+"/mine", tc.body).ExpectInvalid(t, map[string]string{"body": tc.reason})
		})
	}
	if got := storedLLMProfiles(t, app, owner.Id); !reflect.DeepEqual(got, before) {
		t.Fatalf("rejected requests changed the store: %+v, want %+v", got, before)
	}
}

func TestLLMProfileUnknownID(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)

	// Another account's profile looks like one that does not exist.
	other := uuid.New()
	app.SaveLLMKey(t, other, "anthropic", "theirs", "sk-theirs", false)
	theirs := saveLLMProfile(t, app, other, llm.Profile{
		ID: "their-profile", Name: "Theirs", ConnectionID: "theirs", Model: "claude-sonnet-4-5",
	})
	before := storedLLMProfiles(t, app, other)

	for name, id := range map[string]string{
		"unknown": "missing", "malformed": "not%20valid", "another account's": theirs.ID,
	} {
		t.Run(name, func(t *testing.T) {
			path := profilesPath + "/" + id
			authed.Get(t, path).ExpectProblem(t, http.StatusNotFound, "not_found")
			authed.Patch(t, path, llmhttp.UpdateLLMProfileInput{Starred: new(true)}).
				ExpectProblem(t, http.StatusNotFound, "not_found")
			authed.Delete(t, path).ExpectProblem(t, http.StatusNotFound, "not_found")
		})
	}
	authed.Post(t, profilesPath, llmhttp.CreateProfileInput{ConnectionID: "theirs", Model: "claude-sonnet-4-5"}).
		ExpectProblem(t, http.StatusNotFound, "not_found")
	if got := storedLLMProfiles(t, app, other); !reflect.DeepEqual(got, before) {
		t.Fatalf("the other account's profiles changed: %+v, want %+v", got, before)
	}

	// Lists leave the other account out too.
	if got := listLLMProfiles(t, authed); len(got) != 1 || got[0].ConnectionId != "anthropic-test" {
		t.Fatalf("profiles = %+v, want only the signed-in account's", got)
	}
	if got := llmModelNames(listLLMModels(t, authed, modelsPath)); !slices.Equal(got, []string{"anthropic-test/claude-sonnet-4-5"}) {
		t.Fatalf("models = %v, want only the signed-in account's", got)
	}
	authed.Get(t, connectionModelsPath("anthropic", "theirs")).ExpectProblem(t, http.StatusNotFound, "not_found")
}

func TestLLMProfileDeleteDetachesSessions(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	kept := app.SeedLLMProfile(t, owner.Id)
	doomed := harness.Decode[llmhttp.LLMProfile](t, authed.Post(t, profilesPath, llmhttp.CreateProfileInput{
		ConnectionID: kept.ConnectionID, Model: kept.Model, Name: new("Doomed"),
	}), http.StatusCreated)
	project := app.CreateProject(t, authed, "detach")
	detached := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id, ProfileId: &doomed.Id})
	unaffected := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id, ProfileId: &kept.ID})

	authed.Delete(t, profilesPath+"/"+doomed.Id).ExpectStatus(t, http.StatusNoContent)
	authed.Get(t, profilesPath+"/"+doomed.Id).ExpectProblem(t, http.StatusNotFound, "not_found")
	authed.Delete(t, profilesPath+"/"+doomed.Id).ExpectProblem(t, http.StatusNotFound, "not_found")
	if stored := storedLLMProfiles(t, app, owner.Id); len(stored) != 1 || stored[0].ID != kept.ID {
		t.Fatalf("stored profiles = %+v, want only %s", stored, kept.ID)
	}

	// SQLite stores no profile as empty text, which the API shows as null.
	if got := storedSessionProfile(t, app, detached.Id); got != "" {
		t.Fatalf("detached session still stores profile %q", got)
	}
	if got := storedSessionProfile(t, app, unaffected.Id); got != kept.ID {
		t.Fatalf("other session stores profile %q, want %q", got, kept.ID)
	}
	sessionPath := "/api/v1/sessions/" + detached.Id
	resp := authed.Get(t, sessionPath).ExpectStatus(t, http.StatusOK)
	if !bytes.Contains(resp.Body, []byte(`"profile_id":null`)) {
		t.Fatalf("detached session = %s, want a null profile_id", resp.Body)
	}

	// The session refuses messages until its owner picks another profile.
	postTurn(t, authed, detached.Id).ExpectProblem(t, http.StatusConflict, "profile_required")
	if got := app.Runner.Commands(detached.Id, protocol.CommandPrompt); len(got) != 0 {
		t.Fatalf("the harness received prompts without a profile: %+v", got)
	}
	authed.Patch(t, sessionPath, sessionhttp.UpdateSessionInput{ProfileId: &kept.ID}).ExpectStatus(t, http.StatusOK)
	postTurn(t, authed, detached.Id).ExpectStatus(t, http.StatusAccepted)
	app.WaitSessionIdle(t, detached.Id)
	if got := app.Runner.Commands(detached.Id, protocol.CommandPrompt); len(got) != 1 {
		t.Fatalf("the harness received %d prompts after the switch, want 1", len(got))
	}
}

func TestLLMModelRemovedByProviderDetachesSessions(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	catalogs := app.ScriptLLMCatalogs()
	catalogs.Set("sk-old", "gpt-5-mini", "gpt-5", "gpt-5.2")
	app.SaveLLMKey(t, owner.Id, "openai", "work", "sk-old", false)
	project := app.CreateProject(t, authed, "retired")
	sessionOn := func(model string) (sessionhttp.Session, string) {
		t.Helper()
		profile := harness.Decode[llmhttp.LLMProfile](t, authed.Post(t, profilesPath, llmhttp.CreateProfileInput{
			ConnectionID: "work", Model: model,
		}), http.StatusCreated)
		return app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id, ProfileId: &profile.Id}), profile.Id
	}
	messaged, messagedProfile := sessionOn("gpt-5")
	idle, idleProfile := sessionOn("gpt-5.2")

	// An outage proves nothing about a model, so sessions keep theirs. Saving the
	// key again drops the cached list, which makes the next message ask the provider.
	app.SaveLLMKey(t, owner.Id, "openai", "work", "sk-old", true)
	catalogs.Fail("sk-old", llm.ErrProviderUnavailable)
	asked := catalogs.Lookups("sk-old")
	postTurn(t, authed, messaged.Id).ExpectStatus(t, http.StatusAccepted)
	app.WaitSessionIdle(t, messaged.Id)
	if catalogs.Lookups("sk-old") == asked {
		t.Fatal("the message did not ask the provider for its models")
	}
	if got := storedSessionProfile(t, app, messaged.Id); got != messagedProfile {
		t.Fatalf("session profile during an outage = %q, want %q", got, messagedProfile)
	}

	// A complete list without the model does.
	catalogs.Set("sk-new", "gpt-5-mini")
	app.SaveLLMKey(t, owner.Id, "openai", "work", "sk-new", true)
	postTurn(t, authed, messaged.Id).ExpectProblem(t, http.StatusConflict, "profile_required")
	if got := storedSessionProfile(t, app, messaged.Id); got != "" {
		t.Fatalf("session still stores the retired model's profile %q", got)
	}
	if got := len(app.Runner.Commands(messaged.Id, protocol.CommandPrompt)); got != 1 {
		t.Fatalf("the harness received %d prompts, want only the first", got)
	}

	// Choosing a model for a new session checks all profiles, including the idle session's.
	if got := storedSessionProfile(t, app, idle.Id); got != idleProfile {
		t.Fatalf("idle session profile = %q, want %q", got, idleProfile)
	}
	authed.Post(t, "/api/v1/sessions", sessionhttp.CreateSessionInput{ProjectId: project.Id, ProfileId: &idleProfile}).
		ExpectInvalid(t, map[string]string{"profile_id": "invalid"})
	if got := storedSessionProfile(t, app, idle.Id); got != "" {
		t.Fatalf("idle session still stores the retired model's profile %q", got)
	}
}

func TestLLMProfileEditAppliesToNextTurn(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.ScriptLLMCatalogs().Set("sk-work", "claude-sonnet-5-5")
	app.SaveLLMKey(t, owner.Id, "anthropic", "work", "sk-work", false)
	profile := listLLMProfiles(t, authed)[0]
	project := app.CreateProject(t, authed, "effort")
	s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{
		ProjectId: project.Id, Harness: new(httpkit.Claude), ProfileId: &profile.Id,
	})
	const effort = `"effortLevel":"high"`
	if got := app.Runner.WaitForRequest(t, s.Id).Config; bytes.Contains(got, []byte(effort)) {
		t.Fatalf("first start already has the effort level: %s", got)
	}

	authed.Patch(t, profilesPath+"/"+profile.Id, llmhttp.UpdateLLMProfileInput{Thinking: new("high")}).
		ExpectStatus(t, http.StatusOK)
	postTurn(t, authed, s.Id).ExpectStatus(t, http.StatusAccepted)
	app.WaitSessionIdle(t, s.Id)
	if got := app.Runner.WaitForRequest(t, s.Id).Config; !bytes.Contains(got, []byte(effort)) {
		t.Fatalf("harness started with %s, want %s", got, effort)
	}
}

func TestLLMSessionSavesChosenCatalogModel(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.ScriptLLMCatalogs().Set("sk-work", "gpt-5", "gpt-5.2")
	app.SaveLLMKey(t, owner.Id, "openai", "work", "sk-work", false)
	models := listLLMModels(t, authed, modelsPath)
	chosen := models[slices.IndexFunc(models, func(m llmhttp.Model) bool { return m.Model == "gpt-5.2" })]

	// A catalog ID works as a session's profile without saving a profile first.
	project := app.CreateProject(t, authed, "catalog")
	s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{
		ProjectId: project.Id, Harness: new(httpkit.Codex), ProfileId: &chosen.ID,
	})
	if got := app.Runner.WaitForRequest(t, s.Id); got.Model != "gpt-5.2" || got.Key != "sk-work" {
		t.Fatalf("harness started with model %q and key %q", got.Model, got.Key)
	}

	// The server keeps the choice as a profile, which then behaves like any other.
	got := getLLMProfile(t, authed, chosen.ID)
	if got.Name != "gpt-5.2" || got.Model != "gpt-5.2" || got.ConnectionId != "work" || got.IsDefault {
		t.Fatalf("saved choice = %+v", got)
	}
	authed.Delete(t, profilesPath+"/"+chosen.ID).ExpectStatus(t, http.StatusNoContent)
	if got := storedSessionProfile(t, app, s.Id); got != "" {
		t.Fatalf("session still stores the deleted choice %q", got)
	}
}

func TestModelCatalogCombinesConnections(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	if got := authed.Get(t, modelsPath).ExpectStatus(t, http.StatusOK).Body; !bytes.Contains(got, []byte(`"items":[]`)) {
		t.Fatalf("models without a connection = %s, want an empty list", got)
	}

	catalogs := app.ScriptLLMCatalogs()
	for _, c := range []struct {
		id, provider string
		models       []string
	}{
		{"a-openai", "openai", []string{"gpt-5.5", "gpt-5", "gpt-5", "not a model", "whisper-1", "gpt-4.1"}},
		{"b-openai", "openai", []string{"gpt-5"}},
		{"c-anthropic", "anthropic", []string{"claude-sonnet-5-5"}},
		{"d-gemini", "gemini", []string{"gemini-3.1-pro", "gemini-embedding-001"}},
		{"e-openrouter", "openrouter", []string{"google/gemini-2.5-pro"}},
	} {
		catalogs.Set("sk-"+c.id, c.models...)
		app.SaveLLMKey(t, owner.Id, c.provider, c.id, "sk-"+c.id, false)
	}

	// Duplicates, malformed names and models that cannot chat are left out.
	want := []llmhttp.Model{
		{ProviderID: "openai", ConnectionID: "a-openai", Model: "gpt-4.1", ThinkingLevels: []string{}},
		{ProviderID: "openai", ConnectionID: "a-openai", Model: "gpt-5", ThinkingLevels: []string{"low", "medium", "high"}},
		{ProviderID: "openai", ConnectionID: "a-openai", Model: "gpt-5.5", ThinkingLevels: []string{"low", "medium", "high", "xhigh"}},
		{ProviderID: "openai", ConnectionID: "b-openai", Model: "gpt-5", ThinkingLevels: []string{"low", "medium", "high"}},
		{ProviderID: "anthropic", ConnectionID: "c-anthropic", Model: "claude-sonnet-5-5", ThinkingLevels: []string{"low", "medium", "high"}},
		{ProviderID: "gemini", ConnectionID: "d-gemini", Model: "gemini-3.1-pro", ThinkingLevels: []string{"low", "high"}},
		{ProviderID: "openrouter", ConnectionID: "e-openrouter", Model: "google/gemini-2.5-pro", ThinkingLevels: []string{"low", "medium", "high"}},
	}
	all := listLLMModels(t, authed, modelsPath)
	ids := map[string]bool{}
	for i, m := range all {
		ids[m.ID] = true
		if i < len(want) {
			want[i].ID = m.ID
		}
	}
	// reflect.DeepEqual also tells an empty list of levels from null.
	if !reflect.DeepEqual(all, want) {
		t.Fatalf("models = %+v, want %+v", all, want)
	}
	if len(ids) != len(all) {
		t.Fatalf("models share IDs: %+v", all)
	}

	// Each model can be read by ID, and each connection lists only its own.
	for _, m := range []llmhttp.Model{all[1], all[3], all[6]} {
		if got := harness.Decode[llmhttp.Model](t, authed.Get(t, modelsPath+"/"+m.ID), http.StatusOK); !reflect.DeepEqual(got, m) {
			t.Fatalf("model by ID = %+v, want %+v", got, m)
		}
	}
	if got := listLLMModels(t, authed, connectionModelsPath("openai", "a-openai")); !reflect.DeepEqual(got, all[:3]) {
		t.Fatalf("models of a-openai = %+v, want %+v", got, all[:3])
	}
	if got := listLLMModels(t, authed, connectionModelsPath("openai", "b-openai")); !reflect.DeepEqual(got, all[3:4]) {
		t.Fatalf("models of b-openai = %+v, want %+v", got, all[3:4])
	}
}

func TestModelCatalogUnknownIDs(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	catalogs := app.ScriptLLMCatalogs()
	catalogs.Set("sk-work", "gpt-5")
	app.SaveLLMKey(t, owner.Id, "openai", "work", "sk-work", false)
	model := listLLMModels(t, authed, modelsPath)[0]

	for name, path := range map[string]string{
		"model name instead of its ID": modelsPath + "/gpt-5",
		"unknown model ID":             modelsPath + "/model-0000",
		"unknown connection":           connectionModelsPath("openai", "missing"),
		"another provider":             connectionModelsPath("anthropic", "work"),
		"unknown provider":             connectionModelsPath("nope", "work"),
		"malformed connection ID":      connectionModelsPath("openai", "not%20valid"),
	} {
		t.Run(name, func(t *testing.T) {
			authed.Get(t, path).ExpectProblem(t, http.StatusNotFound, "not_found")
		})
	}

	// Removing the connection removes its models.
	for _, p := range listLLMProfiles(t, authed) {
		authed.Delete(t, profilesPath+"/"+p.Id).ExpectStatus(t, http.StatusNoContent)
	}
	if err := app.LLM.DeleteConnection(t.Context(), owner.Id, "work"); err != nil {
		t.Fatalf("delete connection: %v", err)
	}
	authed.Get(t, modelsPath+"/"+model.ID).ExpectProblem(t, http.StatusNotFound, "not_found")
	authed.Get(t, connectionModelsPath("openai", "work")).ExpectProblem(t, http.StatusNotFound, "not_found")
}

func TestModelCatalogIsCachedPerKey(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	catalogs := app.ScriptLLMCatalogs()
	catalogs.Set("sk-old", "gpt-5")
	app.SaveLLMKey(t, owner.Id, "openai", "work", "sk-old", false)
	path := connectionModelsPath("openai", "work")
	expect := func(want ...string) {
		t.Helper()
		if got := llmModelNames(listLLMModels(t, authed, path)); !slices.Equal(got, want) {
			t.Fatalf("models = %v, want %v", got, want)
		}
	}

	// Saving validated the key once. Reads share one more lookup.
	expect("work/gpt-5")
	catalogs.Set("sk-old", "gpt-5", "gpt-5.5")
	expect("work/gpt-5")
	listLLMModels(t, authed, modelsPath)
	if got := catalogs.Lookups("sk-old"); got != 2 {
		t.Fatalf("provider was asked %d times, want 2", got)
	}

	// Another key may see other models, so it starts afresh.
	catalogs.Set("sk-new", "gpt-5.5")
	app.SaveLLMKey(t, owner.Id, "openai", "work", "sk-new", true)
	expect("work/gpt-5.5")
}

func TestModelCatalogDuringProviderOutage(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	catalogs := app.ScriptLLMCatalogs()
	catalogs.Set("sk-used", "gpt-5", "gpt-5.5")
	app.SaveLLMKey(t, owner.Id, "openai", "used", "sk-used", false)
	// A key without visible models connects but gets no starter profiles.
	catalogs.Set("sk-fresh")
	app.SaveLLMKey(t, owner.Id, "anthropic", "fresh", "sk-fresh", false)
	starters := listLLMProfiles(t, authed)
	for _, p := range starters {
		if p.Model != "gpt-5.5" {
			t.Fatalf("starters = %+v, want gpt-5.5 only", starters)
		}
	}
	catalogs.Fail("sk-used", llm.ErrProviderUnavailable)
	catalogs.Fail("sk-fresh", llm.ErrProviderUnavailable)

	// Saved choices stay usable. Without any, the outage is reported.
	saved := []string{"used/gpt-5.5"}
	if got := llmModelNames(listLLMModels(t, authed, connectionModelsPath("openai", "used"))); !slices.Equal(got, saved) {
		t.Fatalf("models of used = %v, want %v", got, saved)
	}
	authed.Get(t, connectionModelsPath("anthropic", "fresh")).ExpectProblem(t, http.StatusBadGateway, "provider_unavailable")
	if got := llmModelNames(listLLMModels(t, authed, modelsPath)); !slices.Equal(got, saved) {
		t.Fatalf("all models = %v, want %v", got, saved)
	}

	authed.Post(t, profilesPath, llmhttp.CreateProfileInput{ConnectionID: "fresh", Model: "claude-sonnet-5-5"}).
		ExpectProblem(t, http.StatusBadGateway, "provider_unavailable")
	if got := listLLMProfiles(t, authed); !reflect.DeepEqual(got, starters) {
		t.Fatalf("profiles = %+v, want %+v", got, starters)
	}
	authed.Post(t, profilesPath, llmhttp.CreateProfileInput{ConnectionID: "used", Model: "gpt-5.5", Name: new("Second")}).
		ExpectStatus(t, http.StatusCreated)
}

func TestModelCatalogEmptyListOverridesSavedProfiles(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	catalogs := app.ScriptLLMCatalogs()
	catalogs.Set("sk-work", "gpt-5")
	app.SaveLLMKey(t, owner.Id, "openai", "work", "sk-work", false)

	// A complete list without models is an answer, not an outage.
	catalogs.Set("sk-work")
	if got := listLLMModels(t, authed, connectionModelsPath("openai", "work")); len(got) != 0 {
		t.Fatalf("models = %+v, want none", got)
	}
	authed.Post(t, profilesPath, llmhttp.CreateProfileInput{ConnectionID: "work", Model: "gpt-5"}).
		ExpectInvalid(t, map[string]string{"model": "invalid"})
	if got := listLLMProfiles(t, authed); len(got) != 1 {
		t.Fatalf("profiles = %+v, want the starter to stay", got)
	}
}

func TestModelCatalogSkipsInactiveConnections(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.ScriptLLMCatalogs().Set("sk-env", "gpt-5")
	environment := []llm.Connection{{
		Metadata: llm.ConnectionMetadata{ID: "env-openai", Name: "Server key", Provider: "openai", AuthType: llm.AuthAPIKey},
		APIKey:   "sk-env",
	}}
	syncKeys := func(keys []llm.Connection) {
		t.Helper()
		if err := app.LLM.SyncEnvironmentKeys(t.Context(), owner.Id, keys); err != nil {
			t.Fatalf("sync environment keys: %v", err)
		}
	}
	syncKeys(environment)
	subscription := llm.Connection{Metadata: llm.ConnectionMetadata{
		ID: "plan", Name: "Claude plan", Provider: llm.ProviderClaude, AuthType: llm.AuthCLI,
	}}
	// Sign-in needs a browser, so these connections go straight into the store.
	store := app.OpenLLMStore(t)
	if err := store.SaveConnection(t.Context(), owner.Id, subscription); err != nil {
		t.Fatalf("save subscription: %v", err)
	}
	if _, err := store.ChatGPTHostID(t.Context()); err != nil {
		t.Fatalf("create ChatGPT host ID: %v", err)
	}
	if _, err := store.UpdateChatGPT(t.Context(), owner.Id, "chatgpt", "ChatGPT", func(*llm.OAuthTokens) (*llm.OAuthTokens, error) {
		return &llm.OAuthTokens{
			ClientID: "client", Subject: "subject", AccessToken: "access", RefreshToken: "refresh", IDToken: "id",
			Scope: "resource.invoke chatgpt.tokens.use.direct", ExpiresAt: time.Now().Add(time.Hour),
		}, nil
	}); err != nil {
		t.Fatalf("save ChatGPT connection: %v", err)
	}

	// A subscription offers its CLI's models. ChatGPT sign-ins cannot run sessions.
	plan := []string{"plan/claude-sonnet-5-5", "plan/claude-haiku-4-5", "plan/claude-opus-5-5"}
	if got, want := llmModelNames(listLLMModels(t, authed, modelsPath)), append([]string{"env-openai/gpt-5"}, plan...); !slices.Equal(got, want) {
		t.Fatalf("models = %v, want %v", got, want)
	}
	onPlan := harness.Decode[llmhttp.LLMProfile](t, authed.Post(t, profilesPath, llmhttp.CreateProfileInput{
		ConnectionID: "plan", Model: "claude-opus-5-5",
	}), http.StatusCreated)
	if !slices.Equal(onPlan.Harnesses, []httpkit.SessionHarness{httpkit.Claude}) {
		t.Fatalf("subscription harnesses = %v, want claude only", onPlan.Harnesses)
	}

	// Without its key or sign-in a connection offers nothing, but keeps its profiles.
	syncKeys(nil)
	subscription.Metadata.NeedsSignIn = true
	if err := store.ReplaceConnection(t.Context(), owner.Id, subscription); err != nil {
		t.Fatalf("sign out of subscription: %v", err)
	}
	if got := listLLMModels(t, authed, modelsPath); len(got) != 0 {
		t.Fatalf("models of inactive connections = %+v, want none", got)
	}
	for connection, model := range map[string]string{
		"env-openai": "gpt-5", "plan": "claude-sonnet-5-5", "chatgpt": "gpt-5.5",
	} {
		authed.Post(t, profilesPath, llmhttp.CreateProfileInput{ConnectionID: connection, Model: model}).
			ExpectInvalid(t, map[string]string{"model": "invalid"})
	}
	if got := listLLMProfiles(t, authed); len(got) != 2 {
		t.Fatalf("profiles = %+v, want the environment starter and the subscription profile", got)
	}

	// The environment key's return revives its models.
	syncKeys(environment)
	if got := llmModelNames(listLLMModels(t, authed, modelsPath)); !slices.Equal(got, []string{"env-openai/gpt-5"}) {
		t.Fatalf("models after the key returned = %v", got)
	}
}

// llmRequests sends one request to every LLM endpoint.
func llmRequests(t *testing.T, client *harness.Client, profileID, modelID string) []*harness.Response {
	t.Helper()
	return []*harness.Response{
		client.Get(t, profilesPath),
		client.Get(t, profilesPath+"/"+profileID),
		client.Post(t, profilesPath, llmhttp.CreateProfileInput{ConnectionID: "anthropic-test", Model: "claude-sonnet-4-5"}),
		client.Patch(t, profilesPath+"/"+profileID, llmhttp.UpdateLLMProfileInput{Starred: new(true)}),
		client.Delete(t, profilesPath+"/"+profileID),
		client.Get(t, modelsPath),
		client.Get(t, modelsPath+"/"+modelID),
		client.Get(t, connectionModelsPath("anthropic", "anthropic-test")),
	}
}

func TestLLMEndpointsRequireAuth(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	profile := app.SeedLLMProfile(t, owner.Id)
	model := listLLMModels(t, authed, modelsPath)[0]

	for _, resp := range llmRequests(t, app.Client(), profile.ID, model.ID) {
		resp.ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	}
	if got := storedLLMProfiles(t, app, owner.Id); !slices.Equal(got, []llm.Profile{profile}) {
		t.Fatalf("stored profiles = %+v, want %+v", got, profile)
	}
}

func TestLLMEndpointsReportDamagedStore(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	profile := app.SeedLLMProfile(t, owner.Id)
	model := listLLMModels(t, authed, modelsPath)[0]
	app.CorruptLLMStore(t)
	damaged, err := os.ReadFile(app.DataDir.LLMStorePath())
	if err != nil {
		t.Fatalf("read damaged store: %v", err)
	}

	for _, resp := range llmRequests(t, authed, profile.ID, model.ID) {
		resp.ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	}
	// Overwriting the file would destroy what an operator could still restore.
	if got, err := os.ReadFile(app.DataDir.LLMStorePath()); err != nil || !bytes.Equal(got, damaged) {
		t.Fatalf("damaged store was rewritten: %q, %v", got, err)
	}
}

func TestLLMProfileConcurrentWritesAreKept(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.ScriptLLMCatalogs().Set("sk-work", "claude-sonnet-5-5")
	app.SaveLLMKey(t, owner.Id, "anthropic", "work", "sk-work", false)
	starter := listLLMProfiles(t, authed)[0]

	// All profiles share one file, so a lost update would drop a whole profile.
	patch := func(in llmhttp.UpdateLLMProfileInput) func() *harness.Response {
		return func() *harness.Response { return authed.Patch(t, profilesPath+"/"+starter.Id, in) }
	}
	requests := []func() *harness.Response{
		patch(llmhttp.UpdateLLMProfileInput{Name: new("Renamed")}),
		patch(llmhttp.UpdateLLMProfileInput{Starred: new(true)}),
		patch(llmhttp.UpdateLLMProfileInput{Thinking: new("low")}),
	}
	want := []string{"Renamed"}
	for i := range 8 {
		name := fmt.Sprintf("Profile %d", i)
		want = append(want, name)
		requests = append(requests, func() *harness.Response {
			return authed.Post(t, profilesPath, llmhttp.CreateProfileInput{
				ConnectionID: "work", Model: "claude-sonnet-5-5", Name: &name,
			})
		})
	}
	for i, resp := range harness.Concurrently(t, requests...) {
		if i < 3 {
			resp.ExpectStatus(t, http.StatusOK)
		} else {
			resp.ExpectStatus(t, http.StatusCreated)
		}
	}

	var names []string
	for _, p := range storedLLMProfiles(t, app, owner.Id) {
		names = append(names, p.Name)
		if p.ID == starter.Id && (p.Name != "Renamed" || !p.Starred || p.Thinking != "low") {
			t.Fatalf("patched profile = %+v, want all three changes", p)
		}
	}
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("stored profiles = %v, want %v", names, want)
	}
}

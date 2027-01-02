package integration_test

import (
	"bytes"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const providersPath = "/api/v1/providers"

func connectionPath(c providerhttp.ProviderConnection) string {
	return connectionsPath(c.ProviderID) + "/" + c.ID
}

// connectKey saves an LLM API key through the API.
func connectKey(t *testing.T, client *harness.Client, provider, key, name string) providerhttp.ProviderConnection {
	t.Helper()
	return harness.Decode[providerhttp.ProviderConnection](t,
		client.Post(t, connectionsPath(provider), providerhttp.CreateProviderConnectionInput{APIKey: &key, Name: &name}), http.StatusCreated)
}

// connectionNames returns "provider/name" for every connection path lists.
func connectionNames(t *testing.T, client *harness.Client, path string) []string {
	t.Helper()
	list := harness.Decode[providerhttp.ProviderConnectionList](t, client.Get(t, path), http.StatusOK)
	names := make([]string, len(list.Connections))
	for i, c := range list.Connections {
		names[i] = c.ProviderID + "/" + c.Name
	}
	return names
}

// resolvedKey returns the API key a session on the connection's profile gets.
func resolvedKey(t *testing.T, app *harness.App, owner uuid.UUID, connectionID string) string {
	t.Helper()
	profiles, err := app.LLM.ListProfiles(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(profiles, func(p llm.Profile) bool { return p.ConnectionID == connectionID })
	if i < 0 {
		t.Fatalf("no profile uses connection %s", connectionID)
	}
	resolved, err := app.LLM.ResolveProfile(t.Context(), owner, profiles[i].ID)
	if err != nil {
		t.Fatal(err)
	}
	return resolved.Connection.APIKey
}

func TestProviderCatalog(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	catalog := func(client *harness.Client, query string) map[string]providerhttp.Provider {
		t.Helper()
		out := map[string]providerhttp.Provider{}
		for _, p := range harness.Decode[providerhttp.ProviderList](t, client.Get(t, providersPath+query), http.StatusOK).Providers {
			out[p.ID] = p
		}
		return out
	}
	ids := func(items map[string]providerhttp.Provider) string {
		names := make([]string, 0, len(items))
		for id := range items {
			names = append(names, id)
		}
		slices.Sort(names)
		return strings.Join(names, " ")
	}

	const git = "azure_devops bitbucket gitea github gitlab"
	const models = "anthropic antigravity-subscription chatgpt claude-subscription gemini openai openrouter"
	all := catalog(authed, "")
	if len(all) != 12 {
		t.Errorf("catalog = %s", ids(all))
	}
	if got := ids(catalog(authed, "?category=git")); got != git {
		t.Errorf("git providers = %s", got)
	}
	if got := ids(catalog(authed, "?category=llm")); got != models {
		t.Errorf("LLM providers = %s", got)
	}

	// The apps build their connect screens from these fields.
	gitlab, chatgpt, openai := all["gitlab"], all["chatgpt"], all["openai"]
	if !gitlab.Available || !gitlab.Capabilities.CustomHost || gitlab.DefaultHost != "gitlab.com" || !slices.Equal(gitlab.AuthMethods, []string{"token"}) || gitlab.TokenURL == "" {
		t.Errorf("gitlab = %+v", gitlab)
	}
	if all["github"].Capabilities.CustomHost || all["bitbucket"].Available {
		t.Errorf("github = %+v, bitbucket = %+v", all["github"], all["bitbucket"])
	}
	if !openai.Available || !slices.Equal(openai.AuthMethods, []string{"api_key"}) || openai.KeyURL == "" {
		t.Errorf("openai = %+v", openai)
	}
	if !chatgpt.Available || !chatgpt.Capabilities.LocalOnly || !slices.Equal(chatgpt.AuthMethods, []string{"subscription"}) {
		t.Errorf("chatgpt = %+v", chatgpt)
	}
	// ChatGPT redirects the browser to this computer, so a proxied client cannot use it.
	remote := authed.WithHeader("X-Forwarded-For", "203.0.113.7")
	if got := harness.Decode[providerhttp.Provider](t, remote.Get(t, providersPath+"/chatgpt"), http.StatusOK); got.Available {
		t.Errorf("chatgpt through a proxy = %+v", got)
	}

	connectKey(t, authed, "openai", "sk-one", "One")
	connectKey(t, authed, "openai", "sk-two", "Two")
	app.SeedGitConnection(t, owner.Id, "ada")
	// Ollama comes from server variables and has no catalog entry of its own.
	if err := app.LLM.SyncEnvironmentKeys(t.Context(), owner.Id, []llm.Connection{{
		Metadata: llm.ConnectionMetadata{ID: "env-ollama", Name: "Ollama (environment)", Provider: llm.ProviderOllama, AuthType: llm.AuthAPIKey},
		BaseURL:  "http://127.0.0.1:1", APIKey: "ollama-key",
	}}); err != nil {
		t.Fatal(err)
	}
	connected := catalog(authed, "?connected=true")
	if got := ids(connected); got != "github ollama openai" {
		t.Errorf("connected providers = %s", got)
	}
	if p := connected["openai"]; !p.Connected || p.ConnectionCount != 2 {
		t.Errorf("openai = %+v, want two connections", p)
	}
	if p := connected["ollama"]; p.Available || len(p.AuthMethods) != 0 || p.ConnectionCount != 1 {
		t.Errorf("ollama = %+v, want a connection without a way to add more", p)
	}
	if got := ids(catalog(authed, "?category=git&connected=false")); got != "azure_devops bitbucket gitea gitlab" {
		t.Errorf("unconnected git providers = %s", got)
	}
	if got := harness.Decode[providerhttp.Provider](t, authed.Get(t, providersPath+"/openai"), http.StatusOK); !reflect.DeepEqual(got, connected["openai"]) {
		t.Errorf("single provider = %+v, listed %+v", got, connected["openai"])
	}

	authed.Get(t, providersPath+"?category=ci").ExpectInvalid(t, map[string]string{"category": "invalid"})
	authed.Get(t, providersPath+"?connected=maybe").ExpectInvalid(t, map[string]string{"connected": "invalid"})
	authed.Get(t, providersPath+"/unknown").ExpectProblem(t, http.StatusNotFound, "not_found")
}

func TestProviderConnectionsListOnlyOwnConnections(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	const all = providersPath + "/connections"
	if got := connectionNames(t, authed, all); len(got) != 0 {
		t.Errorf("connections of a new account = %v", got)
	}

	connectKey(t, authed, "openai", "sk-b", "B")
	first := connectKey(t, authed, "openai", "sk-a", "A")
	connectKey(t, authed, "anthropic", "sk-c", "C")
	git := app.SeedGitConnection(t, owner.Id, "ada")
	other := app.SeedOtherUser(t)
	app.SeedGitConnection(t, other, "stranger")
	stranger := app.SeedLLMProfile(t, other)

	for path, want := range map[string][]string{
		all:                       {"anthropic/C", "github/ada", "openai/A", "openai/B"},
		all + "?category=git":     {"github/ada"},
		all + "?category=llm":     {"anthropic/C", "openai/A", "openai/B"},
		connectionsPath("openai"): {"openai/A", "openai/B"},
		connectionsPath("github"): {"github/ada"},
		connectionsPath("gemini"): {},
	} {
		if got := connectionNames(t, authed, path); !slices.Equal(got, want) {
			t.Errorf("GET %s = %v, want %v", path, got, want)
		}
	}
	authed.Get(t, all+"?category=ci").ExpectInvalid(t, map[string]string{"category": "invalid"})

	// A connection is found only under its own provider and account.
	for _, path := range []string{
		connectionsPath("unknown"),
		connectionsPath("anthropic") + "/" + first.ID,
		connectionsPath("gitlab") + "/" + git.ID,
		connectionsPath("anthropic") + "/" + stranger.ConnectionID,
		connectionsPath("openai") + "/missing",
	} {
		authed.Get(t, path).ExpectProblem(t, http.StatusNotFound, "not_found")
	}
}

func TestProviderRoutesRequireSignIn(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.BootstrapOwner(t, harness.DefaultOwner())
	conn, session := connectionsPath("openai")+"/id", providersPath+"/claude-subscription/auth-sessions/id"
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, providersPath},
		{http.MethodGet, providersPath + "/openai"},
		{http.MethodGet, providersPath + "/connections"},
		{http.MethodGet, connectionsPath("openai")},
		{http.MethodPost, connectionsPath("openai")},
		{http.MethodGet, conn},
		{http.MethodPatch, conn},
		{http.MethodDelete, conn},
		{http.MethodPost, conn + "/signout"},
		{http.MethodPost, providersPath + "/claude-subscription/auth-sessions"},
		{http.MethodGet, session},
		{http.MethodPost, session + "/code"},
		{http.MethodDelete, session},
	} {
		app.Client().Do(t, route.method, route.path, nil).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	}
}

func TestLLMKeyConnectionLifecycle(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	const firstKey, secondKey = "sk-first-secret", "sk-second-secret"

	resp := authed.Post(t, connectionsPath("anthropic"), map[string]string{"api_key": "  " + firstKey + "\n"})
	created := harness.Decode[providerhttp.ProviderConnection](t, resp, http.StatusCreated)
	path := connectionPath(created)
	resp.ExpectHeader(t, "Location", path)
	want := providerhttp.ProviderConnection{
		ID: created.ID, ProviderID: "anthropic", Category: "llm", Name: "Anthropic API",
		Status: "connected", StatusLabel: "Connected", AuthMethod: "api_key",
		LLM: &providerhttp.LLMConnectionDetails{AuthType: "api_key"},
	}
	if !reflect.DeepEqual(created, want) {
		t.Errorf("created = %s", resp.Body)
	}
	if got := resolvedKey(t, app, owner.Id, created.ID); got != firstKey {
		t.Errorf("sessions get key %q", got)
	}

	// The name is optional with a new key, and stays when it is left out.
	want.Name = "Work"
	for _, body := range []map[string]string{{"api_key": firstKey, "name": " Work "}, {"api_key": secondKey}} {
		updated := harness.Decode[providerhttp.ProviderConnection](t, authed.Patch(t, path, body), http.StatusOK)
		if !reflect.DeepEqual(updated, want) {
			t.Errorf("updated = %+v, want %+v", updated, want)
		}
		if got := resolvedKey(t, app, owner.Id, created.ID); got != body["api_key"] {
			t.Errorf("sessions get key %q, want %q", got, body["api_key"])
		}
	}

	// Keys appear neither in responses nor readable on disk.
	stored, err := os.ReadFile(app.DataDir.LLMStorePath())
	if err != nil {
		t.Fatal(err)
	}
	for where, content := range map[string][]byte{
		"create response": resp.Body, "connection": authed.Get(t, path).Body,
		"connection list": authed.Get(t, providersPath+"/connections").Body, "LLM store file": stored,
	} {
		if bytes.Contains(content, []byte(firstKey)) || bytes.Contains(content, []byte(secondKey)) {
			t.Errorf("%s contains an API key", where)
		}
	}

	// Saved model profiles keep the connection in use until they are deleted.
	authed.Delete(t, path).ExpectProblem(t, http.StatusConflict, "provider_connection_in_use")
	profiles, err := app.LLM.ListProfiles(t.Context(), owner.Id)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range profiles {
		if err := app.LLM.DeleteProfile(t.Context(), owner.Id, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	authed.Delete(t, path).ExpectStatus(t, http.StatusNoContent)
	authed.Get(t, path).ExpectProblem(t, http.StatusNotFound, "not_found")
	authed.Delete(t, path).ExpectProblem(t, http.StatusNotFound, "not_found")
}

func TestLLMKeyRefusedByProviderChangesNothing(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	conn := connectKey(t, authed, "openai", "sk-good", "Work")
	app.LLMValidator.RejectKey("sk-rejected", llm.ErrProviderRejected)
	app.LLMValidator.RejectKey("sk-offline", llm.ErrProviderUnavailable)

	for key, want := range map[string]struct {
		status int
		code   string
	}{
		"sk-rejected": {http.StatusUnprocessableEntity, "provider_key_rejected"},
		"sk-offline":  {http.StatusBadGateway, "provider_unavailable"},
	} {
		in := map[string]string{"api_key": key, "name": "Changed"}
		for _, resp := range []*harness.Response{
			authed.Post(t, connectionsPath("openai"), in),
			authed.Patch(t, connectionPath(conn), in),
		} {
			resp.ExpectProblem(t, want.status, want.code)
			if bytes.Contains(resp.Body, []byte(key)) {
				t.Errorf("problem contains the key: %s", resp.Body)
			}
		}
	}
	if got := connectionNames(t, authed, providersPath+"/connections"); !slices.Equal(got, []string{"openai/Work"}) {
		t.Errorf("connections = %v", got)
	}
	if got := resolvedKey(t, app, owner.Id, conn.ID); got != "sk-good" {
		t.Errorf("sessions get key %q", got)
	}
}

func TestConnectionCreateValidation(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	connectKey(t, authed, "openai", "sk-good", "Work")
	app.SeedGitConnection(t, owner.Id, "ada")
	before := authed.Get(t, providersPath+"/connections")

	openai, github := connectionsPath("openai"), connectionsPath("github")
	token := harness.FakeGitToken("grace")
	long := strings.Repeat("a", 101)

	for _, tc := range []struct {
		name, path string
		body       map[string]any
		fields     map[string]string
	}{
		{"no key", openai, map[string]any{}, map[string]string{"api_key": "required"}},
		{"blank key", openai, map[string]any{"api_key": "  "}, map[string]string{"api_key": "required"}},
		{"key with a space", openai, map[string]any{"api_key": "sk one"}, map[string]string{"api_key": "invalid"}},
		{"Git token for an LLM", openai, map[string]any{"token": token}, map[string]string{"token": "invalid"}},
		{"host for an LLM", openai, map[string]any{"api_key": "sk", "host": "example.com"}, map[string]string{"host": "invalid"}},
		{"long LLM name", openai, map[string]any{"api_key": "sk", "name": long}, map[string]string{"name": "invalid"}},
		{"control character in LLM name", openai, map[string]any{"api_key": "sk", "name": "a\x00b"}, map[string]string{"name": "invalid"}},
		{"no token", github, map[string]any{}, map[string]string{"token": "required"}},
		{"blank token", github, map[string]any{"token": " "}, map[string]string{"token": "required"}},
		{"token with a space", github, map[string]any{"token": "one two"}, map[string]string{"token": "invalid"}},
		{"API key for Git", github, map[string]any{"api_key": "sk"}, map[string]string{"api_key": "invalid"}},
		{"host for GitHub", github, map[string]any{"token": token, "host": "example.com"}, map[string]string{"host": "invalid"}},
		{"host with a path", connectionsPath("gitlab"), map[string]any{"token": token, "host": "https://example.com/gitlab"}, map[string]string{"host": "invalid"}},
		{"blank Git name", github, map[string]any{"token": token, "name": " "}, map[string]string{"name": "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) { authed.Post(t, tc.path, tc.body).ExpectInvalid(t, tc.fields) })
	}
	// Providers that are unknown, not supported yet, or sign in another way.
	for _, provider := range []string{"unknown", "bitbucket", "claude-subscription"} {
		authed.Post(t, connectionsPath(provider), map[string]any{"api_key": "sk"}).ExpectProblem(t, http.StatusNotFound, "not_found")
	}
	if after := authed.Get(t, providersPath+"/connections"); !bytes.Equal(after.Body, before.Body) {
		t.Errorf("refused requests changed the connections:\nbefore %s\nafter  %s", before.Body, after.Body)
	}
}

func TestConnectionUpdateValidation(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	key := connectKey(t, authed, "openai", "sk-good", "Work")
	git := app.SeedGitConnection(t, owner.Id, "ada")
	before := authed.Get(t, providersPath+"/connections")
	keyPath, gitPath := connectionPath(key), connectionsPath("github")+"/"+git.ID

	for _, tc := range []struct {
		name, path string
		body       map[string]any
		fields     map[string]string
	}{
		{"LLM name without the key", keyPath, map[string]any{"name": "New"}, map[string]string{"api_key": "required"}},
		{"default LLM connection", keyPath, map[string]any{"is_default": true}, map[string]string{"is_default": "invalid"}},
		{"empty Git update", gitPath, map[string]any{}, map[string]string{"body": "required"}},
		{"API key for Git", gitPath, map[string]any{"api_key": "sk"}, map[string]string{"api_key": "invalid"}},
		{"unset default", gitPath, map[string]any{"is_default": false}, map[string]string{"is_default": "invalid"}},
		{"default with a name", gitPath, map[string]any{"is_default": true, "name": "New"}, map[string]string{"is_default": "invalid"}},
		{"blank Git token", gitPath, map[string]any{"token": ""}, map[string]string{"token": "required"}},
		{"host change", gitPath, map[string]any{"host": "example.com"}, map[string]string{"body": "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) { authed.Patch(t, tc.path, tc.body).ExpectInvalid(t, tc.fields) })
	}
	for name, tc := range map[string]struct {
		path string
		body map[string]any
	}{
		"unknown LLM connection":      {connectionsPath("openai") + "/missing", map[string]any{"api_key": "sk"}},
		"malformed LLM connection ID": {connectionsPath("openai") + "/-bad-", map[string]any{"api_key": "sk"}},
		"key of another provider":     {connectionsPath("anthropic") + "/" + key.ID, map[string]any{"api_key": "sk"}},
		"unknown Git connection":      {connectionsPath("github") + "/missing", map[string]any{"name": "New"}},
		"unknown default connection":  {connectionsPath("github") + "/missing", map[string]any{"is_default": true}},
	} {
		t.Run(name, func(t *testing.T) {
			authed.Patch(t, tc.path, tc.body).ExpectProblem(t, http.StatusNotFound, "not_found")
		})
	}
	if after := authed.Get(t, providersPath+"/connections"); !bytes.Equal(after.Body, before.Body) {
		t.Errorf("refused updates changed the connections:\nbefore %s\nafter  %s", before.Body, after.Body)
	}
}

func TestGitConnectionRenameDefaultAndDelete(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	personal := connectGit(t, authed, "github", harness.FakeGitToken("ada"))
	work := connectGit(t, authed, "github", harness.FakeGitToken("ada-work"))
	read := func(c providerhttp.ProviderConnection) providerhttp.ProviderConnection {
		t.Helper()
		return harness.Decode[providerhttp.ProviderConnection](t, authed.Get(t, connectionPath(c)), http.StatusOK)
	}

	// The same account cannot be connected twice.
	authed.Post(t, connectionsPath("github"), map[string]string{"token": harness.FakeGitToken("ada")}).
		ExpectProblem(t, http.StatusConflict, "provider_connection_conflict")

	renamed := harness.Decode[providerhttp.ProviderConnection](t, authed.Patch(t, connectionPath(work), map[string]string{"name": " Work "}), http.StatusOK)
	if renamed.Name != "Work" || *renamed.Git.Login != "ada-work" {
		t.Errorf("renamed = %+v", renamed)
	}

	// With two connections the owner picks the default, and only one has it.
	for _, pick := range []providerhttp.ProviderConnection{work, personal} {
		authed.Patch(t, connectionPath(pick), map[string]bool{"is_default": true}).ExpectStatus(t, http.StatusOK)
		if w, p := read(work).Git.Default, read(personal).Git.Default; w != (pick.ID == work.ID) || p != (pick.ID == personal.ID) {
			t.Errorf("after choosing %s: work default = %v, personal default = %v", pick.Name, w, p)
		}
	}

	project := harness.Decode[projecthttp.Project](t, authed.Post(t, "/api/v1/projects", map[string]any{
		"repository_url": "https://github.com/ada/engine", "git_connection_id": work.ID,
	}), http.StatusCreated)
	authed.Delete(t, connectionPath(work)).ExpectProblem(t, http.StatusConflict, "provider_connection_in_use")
	read(work)
	authed.Delete(t, "/api/v1/projects/"+project.Id).ExpectStatus(t, http.StatusNoContent)
	authed.Delete(t, connectionPath(work)).ExpectStatus(t, http.StatusNoContent)
	authed.Delete(t, connectionPath(work)).ExpectProblem(t, http.StatusNotFound, "not_found")
	if got := connectionNames(t, authed, connectionsPath("github")); !slices.Equal(got, []string{"github/ada"}) {
		t.Errorf("connections = %v", got)
	}
}

func TestLLMEnvironmentConnectionIsReadOnly(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	sync := func(keys ...llm.Connection) {
		t.Helper()
		if err := app.LLM.SyncEnvironmentKeys(t.Context(), owner.Id, keys); err != nil {
			t.Fatal(err)
		}
	}
	sync(llm.Connection{
		Metadata: llm.ConnectionMetadata{ID: "env-openai", Name: "OpenAI Platform (environment)", Provider: "openai", AuthType: llm.AuthAPIKey},
		APIKey:   "sk-environment",
	})
	path := connectionsPath("openai") + "/env-openai"
	read := func() providerhttp.ProviderConnection {
		t.Helper()
		return harness.Decode[providerhttp.ProviderConnection](t, authed.Get(t, path), http.StatusOK)
	}

	if got := read(); !got.Managed || got.StatusLabel != "Managed by environment" || got.Warning {
		t.Errorf("connection = %+v", got)
	}
	authed.Patch(t, path, map[string]string{"api_key": "sk-mine"}).ExpectProblem(t, http.StatusConflict, "provider_connection_managed")
	authed.Delete(t, path).ExpectProblem(t, http.StatusConflict, "provider_connection_managed")
	if got := resolvedKey(t, app, owner.Id, "env-openai"); got != "sk-environment" {
		t.Errorf("sessions get key %q", got)
	}

	// Removing the variable disables the connection while profiles still use it.
	sync()
	if got := read(); got.Status != "disabled" || !got.Warning || !got.LLM.Disabled {
		t.Errorf("connection without its variable = %+v", got)
	}
}

func TestProviderStorageFailures(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	conn := connectKey(t, authed, "openai", "sk-good", "Work")

	app.CorruptLLMStore(t)
	for _, resp := range []*harness.Response{
		authed.Get(t, providersPath),
		authed.Get(t, providersPath+"/connections"),
		authed.Get(t, connectionPath(conn)),
		authed.Post(t, connectionsPath("openai"), map[string]string{"api_key": "sk-new"}),
		authed.Patch(t, connectionPath(conn), map[string]string{"api_key": "sk-new"}),
		authed.Delete(t, connectionPath(conn)),
		authed.Post(t, connectionPath(conn)+"/signout", nil),
	} {
		resp.ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	}
	// Git providers do not depend on the LLM store.
	git := connectGit(t, authed, "github", harness.FakeGitToken("ada"))

	app.BreakTable(t, "git_connections")
	for _, resp := range []*harness.Response{
		authed.Get(t, connectionsPath("github")),
		authed.Post(t, connectionsPath("github"), map[string]string{"token": harness.FakeGitToken("grace")}),
		authed.Delete(t, connectionPath(git)),
	} {
		resp.ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	}
}

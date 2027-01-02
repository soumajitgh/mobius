package harness

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
)

// OwnerCredentials holds credentials for bootstrapping and signing in.
type OwnerCredentials struct {
	Name     string
	Email    string
	Password string
}

// DefaultOwner returns valid default owner credentials for integration tests.
func DefaultOwner() OwnerCredentials {
	return OwnerCredentials{
		Name:     "Ada Lovelace",
		Email:    "ada@example.com",
		Password: "correct horse battery",
	}
}

// BootstrapOwner creates the installation account via POST /api/v1/auth/setup.
func (a *App) BootstrapOwner(t *testing.T, creds OwnerCredentials) identityhttp.Account {
	t.Helper()
	var account identityhttp.Account
	a.Client().Post(t, "/api/v1/auth/setup", identityhttp.SetupInput{
		Name:                 creds.Name,
		Email:                creds.Email,
		Password:             creds.Password,
		PasswordConfirmation: creds.Password,
	}).ExpectStatus(t, http.StatusCreated).
		ExpectHeader(t, "Location", "/api/v1/account").
		DecodeData(t, &account)
	return account
}

// Login exchanges credentials via POST /api/v1/auth/login and returns the token
// pair along with an authenticated Client.
func (a *App) Login(t *testing.T, email, password string, headers ...map[string]string) (identityhttp.TokenPair, *Client) {
	t.Helper()
	client := a.Client()
	for _, h := range headers {
		client = client.WithHeaders(h)
	}
	var pair identityhttp.TokenPair
	client.Post(t, "/api/v1/auth/login", identityhttp.LoginInput{
		Email:    email,
		Password: password,
	}).ExpectStatus(t, http.StatusOK).DecodeData(t, &pair)
	return pair, a.Client().WithBearer(pair.AccessToken)
}

// BootstrapAndLogin creates the default owner account and signs in.
func (a *App) BootstrapAndLogin(t *testing.T) (identityhttp.Account, identityhttp.TokenPair, *Client) {
	t.Helper()
	creds := DefaultOwner()
	account := a.BootstrapOwner(t, creds)
	pair, client := a.Login(t, creds.Email, creds.Password)
	return account, pair, client
}

// CreateProject creates a project via POST /api/v1/projects.
func (a *App) CreateProject(t *testing.T, client *Client, name string) projecthttp.Project {
	t.Helper()
	var created projecthttp.Project
	client.Post(t, "/api/v1/projects", map[string]any{
		"name": name,
	}).ExpectStatus(t, http.StatusCreated).DecodeData(t, &created)
	return created
}

// SeedLLMProfile saves an Anthropic API key connection and returns its starter
// profile so session creation tests do not have to configure LLM providers via HTTP.
func (a *App) SeedLLMProfile(t *testing.T, ownerID uuid.UUID) llm.Profile {
	t.Helper()
	res, err := a.LLM.SaveAPIKey(t.Context(), ownerID, llm.APIKeyInput{
		ID:       "anthropic-test",
		Name:     "Anthropic Test",
		Provider: "anthropic",
		Key:      "sk-ant-integration-test-key",
	})
	if err != nil {
		t.Fatalf("seed LLM connection: %v", err)
	}
	if res.CreatedProfiles == 0 {
		t.Fatalf("expected starter profile for seeded LLM connection")
	}
	profiles, err := a.LLM.ListProfiles(t.Context(), ownerID)
	if err != nil {
		t.Fatalf("list seeded LLM profiles: %v", err)
	}
	if len(profiles) == 0 {
		t.Fatalf("expected at least one LLM profile after seeding connection")
	}
	return profiles[0]
}

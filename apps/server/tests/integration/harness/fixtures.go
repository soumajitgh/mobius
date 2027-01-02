package harness

import (
	"fmt"
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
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

// SeedGitConnection connects the FakeGitProvider account named login. The App
// must be built with WithGitProviders(NewFakeGitProvider()), because the default
// adapters call the real provider APIs.
func (a *App) SeedGitConnection(t *testing.T, ownerID uuid.UUID, login string) gitprovider.Connection {
	t.Helper()
	for _, p := range a.Git.Providers() {
		fake, ok := p.(*FakeGitProvider)
		if !ok {
			continue
		}
		conn, err := a.Git.Connect(t.Context(), ownerID, fake.Kind(), fake.Token(login))
		if err != nil {
			t.Fatalf("seed Git connection %q: %v", login, err)
		}
		return conn
	}
	t.Fatal("SeedGitConnection requires harness.New(t, harness.WithGitProviders(harness.NewFakeGitProvider()))")
	return gitprovider.Connection{}
}

// FailInserts makes every later INSERT (including upserts) into table fail, so
// tests can prove that a multi-table write rolls back.
func (a *App) FailInserts(t *testing.T, table string) {
	t.Helper()
	trigger := fmt.Sprintf(
		`CREATE TRIGGER fail_%[1]s BEFORE INSERT ON %[1]s BEGIN SELECT RAISE(ABORT, 'forced by test'); END`, table)
	if err := a.DB.WithContext(t.Context()).Exec(trigger).Error; err != nil {
		t.Fatalf("install failing trigger on %s: %v", table, err)
	}
}

// BreakTable renames table so that every later query on it fails, as a damaged
// database would.
func (a *App) BreakTable(t *testing.T, table string) {
	t.Helper()
	if err := a.DB.WithContext(t.Context()).Exec(fmt.Sprintf("ALTER TABLE %[1]s RENAME TO broken_%[1]s", table)).Error; err != nil {
		t.Fatalf("break table %s: %v", table, err)
	}
}

// CorruptLLMStore overwrites the encrypted LLM store with unreadable content.
func (a *App) CorruptLLMStore(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(a.DataDir.LLMStorePath(), []byte("not a credential store"), 0o600); err != nil {
		t.Fatalf("corrupt LLM store: %v", err)
	}
}

// Concurrently sends requests at the same time and returns their responses in
// order. Stay within the write limit's burst of 20 requests per account.
func Concurrently(t *testing.T, requests ...func() *Response) []*Response {
	t.Helper()
	responses := make([]*Response, len(requests))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, send := range requests {
		wg.Go(func() {
			<-start
			responses[i] = send()
		})
	}
	close(start)
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	return responses
}

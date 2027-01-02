package harness

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"golang.org/x/crypto/argon2"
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

// BootstrapAndLogin stores the default owner and opens a signed-in session for
// them. It skips the sign-up and login endpoints, because hashing passwords
// under the race detector took most of the suite's time. Tests of those
// endpoints use BootstrapOwner and Login. Login also works after this.
func (a *App) BootstrapAndLogin(t *testing.T) (identityhttp.Account, identityhttp.TokenPair, *Client) {
	t.Helper()
	creds := DefaultOwner()
	owner := identity.Account{ID: uuid.New(), Name: creds.Name, Email: creds.Email, Role: "admin", IsActive: true}
	err := identitysqlite.New(a.DB).Bootstrap(t.Context(), identity.Credentials{Account: owner, PasswordHash: defaultOwnerHash()})
	if err != nil {
		t.Fatalf("store owner: %v", err)
	}
	pair, err := a.Identity.DevAutolink(t.Context(), "mobius-integration-test/1.0", "127.0.0.1")
	if err != nil {
		t.Fatalf("open owner session: %v", err)
	}
	account := identityhttp.Account{
		Id: owner.ID, Name: owner.Name, Email: owner.Email, Role: identityhttp.Admin, IsActive: true,
	}
	tokens := identityhttp.TokenPair{
		AccessToken: pair.Access, RefreshToken: pair.Refresh, ExpiresIn: int(identity.AccessTokenTTL.Seconds()),
	}
	return account, tokens, a.Client().WithBearer(pair.Access)
}

// defaultOwnerHash hashes the default owner's password once, in the format the
// server stores.
var defaultOwnerHash = sync.OnceValue(func() string {
	salt := []byte("integration-test")
	key := argon2.IDKey([]byte(DefaultOwner().Password), salt, 3, 32768, 1, 32)
	enc := base64.RawStdEncoding
	return "$argon2id$v=19$m=32768,t=3,p=1$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(key)
})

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

// SeedGitConnection connects the FakeGitProvider account named login.
func (a *App) SeedGitConnection(t *testing.T, ownerID uuid.UUID, login string) gitprovider.Connection {
	t.Helper()
	conn, err := a.Git.Connect(t.Context(), ownerID, gitprovider.GitHub, FakeGitToken(login))
	if err != nil {
		t.Fatalf("seed Git connection %q: %v", login, err)
	}
	return conn
}

// SeedOtherUser stores a second user, so tests can prove that one account
// cannot reach another's data. The user is a deleted one, because the database
// allows a single active account.
func (a *App) SeedOtherUser(t *testing.T) uuid.UUID {
	t.Helper()
	id := uuid.New()
	err := a.DB.WithContext(t.Context()).Exec(
		`INSERT INTO users (id, name, email, password_hash, deleted_at) VALUES (?, 'Other', 'other@example.com', '', ?)`, id.String(), database.FormatTimestamp(a.Clock.Now())).Error
	if err != nil {
		t.Fatalf("seed second user: %v", err)
	}
	return id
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

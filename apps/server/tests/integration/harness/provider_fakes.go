package harness

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
)

// CLILoginURL is the sign-in page FakeCLILogin sends the user to, and
// CLILoginCode is the only one-time code it accepts.
const (
	CLILoginURL  = "https://cli.example.test/authorize"
	CLILoginCode = "correct-code"
)

// FakeCLILogin signs in to a Claude or Antigravity subscription without running
// a provider CLI. Install it with App.UseCLILogin.
type FakeCLILogin struct {
	mu         sync.Mutex
	signedIn   map[string]bool
	signOutErr error
	hold       chan struct{}
}

var _ llm.CLILogin = (*FakeCLILogin)(nil)

// UseCLILogin makes provider's subscription available. Call it before the
// first request.
func (a *App) UseCLILogin(provider string) *FakeCLILogin {
	login := &FakeCLILogin{signedIn: map[string]bool{}}
	if a.LLM.CLIs == nil {
		a.LLM.CLIs = map[string]llm.CLILogin{}
	}
	a.LLM.CLIs[provider] = login
	return login
}

// SignedIn reports whether the connection's CLI holds credentials. known is
// false when it has no login directory.
func (c *FakeCLILogin) SignedIn(connectionID string) (signedIn, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	signedIn, known = c.signedIn[connectionID]
	return signedIn, known
}

// Logins returns how many login directories exist.
func (c *FakeCLILogin) Logins() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.signedIn)
}

// FailSignOut makes later sign-outs fail. A nil error restores them.
func (c *FakeCLILogin) FailSignOut(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.signOutErr = err
}

// HoldSignIn keeps sign-ins with an accepted code from finishing until release
// is called.
func (c *FakeCLILogin) HoldSignIn() (release func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	hold := make(chan struct{})
	c.hold = hold
	return sync.OnceFunc(func() { close(hold) })
}

func (c *FakeCLILogin) SignIn(ctx context.Context, _ uuid.UUID, id string, prompt llm.CodePrompt) error {
	c.mu.Lock()
	if _, known := c.signedIn[id]; !known {
		c.signedIn[id] = false
	}
	c.mu.Unlock()
	code, err := prompt(ctx, CLILoginURL)
	if err != nil {
		return err
	}
	if code != CLILoginCode {
		return llm.ErrCLISignInFailed
	}
	c.mu.Lock()
	c.signedIn[id] = true
	hold := c.hold
	c.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (c *FakeCLILogin) SignOut(_ context.Context, _ uuid.UUID, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.signOutErr != nil {
		return c.signOutErr
	}
	c.signedIn[id] = false
	return nil
}

func (c *FakeCLILogin) LoginDir(uuid.UUID, string) (string, error) {
	return "", errors.New("FakeCLILogin has no login directories")
}

func (c *FakeCLILogin) Remove(_ uuid.UUID, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.signedIn, id)
	return nil
}

// SetSignIn replaces the browser sign-in, which fails by default.
func (a *FakeChatGPTAuth) SetSignIn(fn func(ctx context.Context, hostID string, previous *llm.OAuthTokens, open llm.BrowserOpener, returnURL string) (llm.OAuthTokens, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.signInFn = fn
}

// SetRevoke replaces the token revocation, which succeeds by default.
func (a *FakeChatGPTAuth) SetRevoke(fn func(ctx context.Context, current llm.OAuthTokens) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.revokeFn = fn
}

// ChatGPTTokens returns the tokens of a ChatGPT account with an active plan.
func ChatGPTTokens(account string) llm.OAuthTokens {
	return llm.OAuthTokens{
		AccessToken: "chatgpt-access-" + account, RefreshToken: "chatgpt-refresh-" + account, IDToken: "chatgpt-id-" + account,
		ClientID: "mobius-test-client", Subject: "subject-" + account, Email: account + "@example.com",
		Scope: "resource.invoke chatgpt.tokens.use.direct", ExpiresAt: time.Now().Add(time.Hour),
	}
}

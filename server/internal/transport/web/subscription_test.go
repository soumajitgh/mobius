package web_test

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
)

// fakeLogin is a provider CLI whose sign-in page is link.
type fakeLogin struct {
	link     string
	ready    chan struct{} // delays the link when set
	mu       sync.Mutex
	signedIn map[string]bool
	removed  int
}

func (c *fakeLogin) SignIn(ctx context.Context, _ uuid.UUID, id string, prompt llm.CodePrompt) error {
	if c.ready != nil {
		select {
		case <-c.ready:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	code, err := prompt(ctx, c.link)
	if err != nil {
		return err
	}
	if code != "good-code" {
		return llm.ErrCLISignInFailed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.signedIn[id] = true
	return nil
}

func (c *fakeLogin) SignOut(_ context.Context, _ uuid.UUID, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.signedIn, id)
	return nil
}

func (c *fakeLogin) LoginDir(owner uuid.UUID, id string) (string, error) {
	return filepath.Join("/logins", owner.String(), id), nil
}

func (c *fakeLogin) Remove(uuid.UUID, string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removed++
	return nil
}

// The tab that the first click opens can be there before the provider's link.
func TestSignInTabWaitsForLink(t *testing.T) {
	f := setup(t, nil)
	cli := &fakeLogin{link: "https://claude.ai/oauth/authorize?state=example", ready: make(chan struct{}), signedIn: map[string]bool{}}
	f.sdk.CLIs = map[string]llm.CLILogin{llm.ProviderClaude: cli}
	input := url.Values{"provider": {llm.ProviderClaude}, "name": {"Personal"}}
	path := f.request("POST", "/web/settings/providers/connect", f.first, input, true).Header().Get("HX-Redirect")
	expect(t, f.request("GET", path+"/open", f.first, nil, false), 200, "Preparing Claude sign-in…")
	expect(t, f.request("GET", path+"/open", f.first, nil, true), 204, "")
	close(cli.ready)
	// The status page skips the button that opens the tab.
	f.waitFor(t, path, "Sign-in code")
	if w := f.request("GET", path+"/open", f.first, nil, true); w.Header().Get("HX-Redirect") != cli.link {
		t.Fatal("the waiting tab did not reach the sign-in page", w.Code)
	}
}

func TestAdminAntigravitySubscription(t *testing.T) {
	f := setup(t, nil)
	cli := &fakeLogin{link: "https://accounts.google.com/o/oauth2/auth?state=example", signedIn: map[string]bool{}}
	f.sdk.CLIs = map[string]llm.CLILogin{llm.ProviderAntigravity: cli}
	const providers = "/web/settings/providers"
	input := url.Values{"provider": {llm.ProviderAntigravity}, "name": {"Personal"}}
	expect(t, f.request("GET", providers+"/connect?provider="+llm.ProviderAntigravity, f.first, nil, false), 200, "Continue with Google")
	start := func(path string, form url.Values) string {
		t.Helper()
		location := f.request("POST", path, f.first, form, true).Header().Get("HX-Redirect")
		f.openSignIn(t, location, cli.link)
		return location
	}
	path := start(providers+"/connect", input)
	expect(t, f.request("POST", path+"/code", f.first, url.Values{"code": {"bad-code"}}, false), 303, "")
	f.waitFor(t, path, "Google did not accept the sign-in.")
	path = start(providers+"/connect", input)
	expect(t, f.request("POST", path+"/code", f.first, url.Values{"code": {"good-code"}}, false), 303, "")
	f.waitFor(t, path, "/web/settings/llm?saved=")

	list, err := f.sdk.ListConnections(t.Context(), f.first.owner)
	if err != nil || len(list) != 1 || list[0].Provider != llm.ProviderAntigravity || !cli.signedIn[list[0].ID] {
		t.Fatal(list, err)
	}
	profiles, err := session.UsableProfiles(t.Context(), f.sdk, f.first.owner)
	if err != nil || len(profiles) == 0 {
		t.Fatal(profiles, err)
	}
	for _, p := range profiles {
		if len(p.Harnesses) != 1 || p.Harnesses[0] != session.HarnessAntigravity {
			t.Errorf("%s runs on %v", p.Model, p.Harnesses)
		}
	}
	expect(t, f.request("POST", providers+"/"+list[0].ID+"/signout", f.first, nil, false), 303, "")
	_, err = f.sdk.ResolveProfile(t.Context(), f.first.owner, profiles[0].ID)
	if signedOut, ok := errors.AsType[llm.SignInRequiredError](err); !ok || signedOut.Name() != "Antigravity" || cli.signedIn[list[0].ID] {
		t.Fatal("a signed-out subscription still runs sessions", err)
	}
}

func TestAdminClaudeSubscription(t *testing.T) {
	f := setup(t, nil)
	cli := &fakeLogin{link: "https://claude.ai/oauth/authorize?state=example", signedIn: map[string]bool{}}
	f.sdk.CLIs = map[string]llm.CLILogin{llm.ProviderClaude: cli}
	const settings, providers = "/web/settings/llm", "/web/settings/providers"
	const connect = providers + "/connect"
	const peer, origin = "192.0.2.1:1000", "http://127.0.0.1"
	input := url.Values{"provider": {llm.ProviderClaude}, "name": {"Personal Claude"}}
	// Unlike ChatGPT, the sign-in works when the browser is on another computer.
	expect(t, f.send("GET", connect+"?provider="+llm.ProviderClaude, f.first, nil, false, peer, ""), 200, "Continue with Claude")
	start := func(path string, form url.Values) string {
		t.Helper()
		w := f.send("POST", path, f.first, form, true, peer, origin)
		location := w.Header().Get("HX-Redirect")
		if w.Code != 200 || !strings.HasPrefix(location, providers+"/oauth/") {
			t.Fatal("sign-in did not return a waiting page", w.Code)
		}
		f.openSignIn(t, location, cli.link)
		return location
	}

	rejected := start(connect, input)
	expect(t, f.request("GET", rejected+"/open", f.second, nil, false), 404, "")
	// Opening the page again keeps the revision, so polling leaves a typed code alone.
	page := f.request("GET", rejected, f.first, nil, true).Body.String()
	expect(t, f.request("GET", rejected+"/open", f.first, nil, false), 303, "")
	if f.request("GET", rejected, f.first, nil, true).Body.String() != page {
		t.Fatal("opening the sign-in page again redrew the code form")
	}
	// Under no-referrer, browsers post the page's forms with "Origin: null",
	// which the CSRF check rejects.
	if policy := f.request("GET", rejected, f.first, nil, false).Header().Get("Referrer-Policy"); policy != "same-origin" {
		t.Fatalf("Referrer-Policy = %q", policy)
	}
	expect(t, f.request("POST", rejected+"/code", f.second, url.Values{"code": {"good-code"}}, false), 404, "")
	expect(t, f.request("POST", rejected+"/code", f.first, url.Values{"code": {"bad-code"}}, false), 303, "")
	f.waitFor(t, rejected, "Claude did not accept the sign-in.")
	if list, err := f.sdk.ListConnections(t.Context(), f.first.owner); err != nil || len(list) != 0 || cli.removed != 1 {
		t.Fatal("a rejected sign-in left a connection or login directory", list, cli.removed, err)
	}

	path := start(connect, input)
	expect(t, f.request("POST", path+"/code", f.first, url.Values{"code": {" good-code\n"}}, false), 303, "")
	f.waitFor(t, path, settings+"?saved=")
	list, err := f.sdk.ListConnections(t.Context(), f.first.owner)
	if err != nil || len(list) != 1 || list[0].AuthType != llm.AuthCLI || list[0].NeedsSignIn {
		t.Fatal(list, err)
	}
	id := list[0].ID
	profiles, err := session.UsableProfiles(t.Context(), f.sdk, f.first.owner)
	if err != nil || len(profiles) != 3 || len(profiles[0].Harnesses) != 1 || profiles[0].Harnesses[0] != session.HarnessClaude {
		t.Fatal("subscription models are not offered to Claude Code alone", profiles, err)
	}
	login := func() string {
		t.Helper()
		dir, err := f.sdk.ProfileLogin(t.Context(), f.first.owner, profiles[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	if login() != filepath.Join("/logins", f.first.owner.String(), id) {
		t.Fatal("wrong login directory", login())
	}
	// Titles cannot run on a CLI sign-in, so they use another connection.
	if got, err := f.sdk.WorkflowDefaults().DefaultProfile(t.Context(), f.first.owner); err != nil || got != "" {
		t.Fatal(got, err)
	}
	if _, err := f.sdk.SaveAPIKey(t.Context(), f.first.owner, llm.APIKeyInput{ID: "key", Provider: "anthropic", Key: "example-key"}); err != nil {
		t.Fatal(err)
	}
	got, err := f.sdk.WorkflowDefaults().DefaultProfile(t.Context(), f.first.owner)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := f.sdk.GetProfile(t.Context(), f.first.owner, got); err != nil || p.ConnectionID != "key" {
		t.Fatal(p, err)
	}

	// Both kinds appear in their own list, under names that tell them apart.
	page = f.request("GET", settings, f.first, nil, false).Body.String()
	_, page, _ = strings.Cut(page, `aria-label="Subscriptions"`)
	subscriptions, apiKeys, _ := strings.Cut(page, `aria-label="API keys"`)
	if !strings.Contains(subscriptions, "Claude subscription") || strings.Contains(subscriptions, "Anthropic API") || !strings.Contains(apiKeys, "Anthropic API") {
		t.Fatal("subscriptions and API keys are not separate")
	}

	expect(t, f.request("POST", providers+"/"+id+"/remove", f.first, nil, false), 409, "")
	expect(t, f.request("POST", providers+"/"+id+"/signout", f.first, nil, false), 303, "")
	expect(t, f.request("GET", settings, f.first, nil, false), 200, "Reconnect required")
	if _, err := f.sdk.ResolveProfile(t.Context(), f.first.owner, profiles[0].ID); !errors.Is(err, llm.SignInRequiredError{Provider: llm.ProviderClaude}) || login() != "" {
		t.Fatal("a signed-out subscription still runs sessions", err)
	}
	path = start(providers+"/"+id+"/reconnect", nil)
	expect(t, f.request("POST", path+"/code", f.first, url.Values{"code": {"good-code"}}, false), 303, "")
	f.waitFor(t, path, settings+"?saved=")
	if list, err := f.sdk.ListConnections(t.Context(), f.first.owner); err != nil || len(list) != 2 || login() == "" {
		t.Fatal(list, err)
	}

	// A Mobius session that ends during sign-in must not keep the new login.
	path = start(connect, input)
	p, err := f.ids.Authenticate(t.Context(), f.first.token)
	if err != nil || f.ids.Logout(t.Context(), p) != nil {
		t.Fatal("could not revoke test session", err)
	}
	if w := f.request("POST", path+"/code", f.first, url.Values{"code": {"good-code"}}, true); w.Header().Get("HX-Redirect") != "/web/signin" {
		t.Fatal("revoked session submitted a code", w.Code)
	}
}

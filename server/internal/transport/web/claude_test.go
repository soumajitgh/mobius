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

type claudeCLI struct {
	mu       sync.Mutex
	signedIn map[string]bool
	removed  int
}

func (c *claudeCLI) SignIn(ctx context.Context, _ uuid.UUID, id string, prompt llm.CodePrompt) error {
	code, err := prompt(ctx, "https://claude.ai/oauth/authorize?state=example")
	if err != nil {
		return err
	}
	if code != "good-code" {
		return llm.ErrClaudeSignInFailed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.signedIn[id] = true
	return nil
}

func (c *claudeCLI) SignOut(_ context.Context, _ uuid.UUID, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.signedIn, id)
	return nil
}

func (c *claudeCLI) LoginDir(owner uuid.UUID, id string) (string, error) {
	return filepath.Join("/logins", owner.String(), id), nil
}

func (c *claudeCLI) Remove(uuid.UUID, string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removed++
	return nil
}

func TestAdminClaudeSubscription(t *testing.T) {
	f := setup(t, nil)
	cli := &claudeCLI{signedIn: map[string]bool{}}
	f.sdk.Claude = cli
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
		f.waitFor(t, location, "Sign-in code")
		return location
	}

	rejected := start(connect, input)
	expect(t, f.request("GET", rejected, f.first, nil, true), 200, `href="https://claude.ai/oauth/authorize?state=example"`)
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
	page := f.request("GET", settings, f.first, nil, false).Body.String()
	_, page, _ = strings.Cut(page, `aria-label="Subscriptions"`)
	subscriptions, apiKeys, _ := strings.Cut(page, `aria-label="API keys"`)
	if !strings.Contains(subscriptions, "Claude subscription") || strings.Contains(subscriptions, "Anthropic API") || !strings.Contains(apiKeys, "Anthropic API") {
		t.Fatal("subscriptions and API keys are not separate")
	}

	expect(t, f.request("POST", providers+"/"+id+"/remove", f.first, nil, false), 409, "")
	expect(t, f.request("POST", providers+"/"+id+"/signout", f.first, nil, false), 303, "")
	expect(t, f.request("GET", settings, f.first, nil, false), 200, "Reconnect required")
	if _, err := f.sdk.ResolveProfile(t.Context(), f.first.owner, profiles[0].ID); !errors.Is(err, llm.ErrClaudeSignInRequired) || login() != "" {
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

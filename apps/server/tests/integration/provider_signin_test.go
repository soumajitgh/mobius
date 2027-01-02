package integration_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/providers/chatgpt"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const chatGPTLoginURL = "https://auth.openai.com/api/accounts/authorize?client_id=test"

func signInPath(s providerhttp.LLMAuthSession) string {
	return providersPath + "/" + s.Provider + "/auth-sessions/" + s.Id
}

// startSignIn starts a subscription sign-in. A nil body uses the defaults.
func startSignIn(t *testing.T, client *harness.Client, provider string, body any) providerhttp.LLMAuthSession {
	t.Helper()
	resp := client.Post(t, providersPath+"/"+provider+"/auth-sessions", body)
	s := harness.Decode[providerhttp.LLMAuthSession](t, resp, http.StatusCreated)
	resp.ExpectHeader(t, "Location", signInPath(s))
	return s
}

// waitSignIn polls the sign-in, as the apps do, until it reaches status. The
// interval keeps a slow run within the read limit.
func waitSignIn(t *testing.T, client *harness.Client, s providerhttp.LLMAuthSession, status providerhttp.LLMAuthSessionStatus) providerhttp.LLMAuthSession {
	t.Helper()
	return pollSignIn(t, client, s, string(status), func(s providerhttp.LLMAuthSession) bool { return s.Status == status })
}

func pollSignIn(t *testing.T, client *harness.Client, s providerhttp.LLMAuthSession, what string, done func(providerhttp.LLMAuthSession) bool) providerhttp.LLMAuthSession {
	t.Helper()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(harness.WaitTimeout)
	for {
		got := harness.Decode[providerhttp.LLMAuthSession](t, client.Get(t, signInPath(s)), http.StatusOK)
		if done(got) {
			return got
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("sign-in = %+v, want %s", got, what)
		}
	}
}

func submitCode(t *testing.T, client *harness.Client, s providerhttp.LLMAuthSession, code string) *harness.Response {
	t.Helper()
	return client.Post(t, signInPath(s)+"/code", providerhttp.SubmitLLMAuthCodeInput{Code: code})
}

// signInWithCode connects a CLI subscription and returns the connection.
func signInWithCode(t *testing.T, client *harness.Client, provider string) providerhttp.ProviderConnection {
	t.Helper()
	s := startSignIn(t, client, provider, nil)
	waitSignIn(t, client, s, providerhttp.LLMAuthSessionStatusAwaitingCode)
	submitCode(t, client, s, harness.CLILoginCode).ExpectStatus(t, http.StatusOK)
	waitSignIn(t, client, s, providerhttp.LLMAuthSessionStatusSucceeded)
	return harness.Decode[providerhttp.ProviderConnection](t, client.Get(t, connectionsPath(provider)+"/"+s.ConnectionId), http.StatusOK)
}

func TestSubscriptionSignInWithCode(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ provider, name string }{
		{llm.ProviderClaude, "Claude subscription"},
		{llm.ProviderAntigravity, "Antigravity subscription"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			t.Parallel()
			app := harness.New(t)
			cli := app.UseCLILogin(tc.provider)
			owner, _, authed := app.BootstrapAndLogin(t)

			started := startSignIn(t, authed, tc.provider, nil)
			if started.Status != providerhttp.LLMAuthSessionStatusPending || started.ConnectionId == "" || !started.ExpiresAt.After(time.Now()) {
				t.Errorf("started = %+v", started)
			}
			waiting := waitSignIn(t, authed, started, providerhttp.LLMAuthSessionStatusAwaitingCode)
			if !waiting.WantsCode || waiting.CodeSubmitted || waiting.AuthorizeUrl == nil || *waiting.AuthorizeUrl != harness.CLILoginURL || waiting.Revision <= started.Revision {
				t.Errorf("waiting = %+v", waiting)
			}
			// Starting again, for example after a page reload, joins the same attempt.
			if again := startSignIn(t, authed, tc.provider, nil); again.Id != started.Id {
				t.Errorf("second start opened attempt %s, want %s", again.Id, started.Id)
			}

			submitCode(t, authed, started, "  ").ExpectInvalid(t, map[string]string{"code": "required"})
			submitted := harness.Decode[providerhttp.LLMAuthSession](t, submitCode(t, authed, started, " "+harness.CLILoginCode+" "), http.StatusOK)
			if !submitted.CodeSubmitted || submitted.Status != providerhttp.LLMAuthSessionStatusCompleting {
				t.Errorf("submitted = %+v", submitted)
			}
			submitCode(t, authed, started, harness.CLILoginCode).ExpectProblem(t, http.StatusConflict, "auth_code_not_expected")

			done := waitSignIn(t, authed, started, providerhttp.LLMAuthSessionStatusSucceeded)
			if done.AuthorizeUrl != nil || done.ErrorCode != nil {
				t.Errorf("finished = %+v", done)
			}
			conn := harness.Decode[providerhttp.ProviderConnection](t, authed.Get(t, connectionsPath(tc.provider)+"/"+started.ConnectionId), http.StatusOK)
			if conn.Name != tc.name || conn.Status != "connected" || conn.AuthMethod != "subscription" || conn.LLM.NeedsSignIn {
				t.Errorf("connection = %+v %+v", conn, conn.LLM)
			}
			if signedIn, _ := cli.SignedIn(conn.ID); !signedIn {
				t.Error("the CLI is not signed in")
			}
			// Sessions can use the subscription at once.
			profiles, err := app.LLM.ListProfiles(t.Context(), owner.Id)
			if err != nil || len(profiles) == 0 || profiles[0].ConnectionID != conn.ID {
				t.Errorf("starter profiles = %+v, %v", profiles, err)
			}
		})
	}
}

func TestSubscriptionSignInFailuresLeaveNoConnection(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	cli := app.UseCLILogin(llm.ProviderClaude)
	_, _, authed := app.BootstrapAndLogin(t)
	expectNothing := func(when string) {
		t.Helper()
		if got := connectionNames(t, authed, providersPath+"/connections"); len(got) != 0 || cli.Logins() != 0 {
			t.Errorf("%s left connections %v and %d login directories", when, got, cli.Logins())
		}
	}

	wrong := startSignIn(t, authed, llm.ProviderClaude, nil)
	waitSignIn(t, authed, wrong, providerhttp.LLMAuthSessionStatusAwaitingCode)
	submitCode(t, authed, wrong, "wrong-code").ExpectStatus(t, http.StatusOK)
	failed := waitSignIn(t, authed, wrong, providerhttp.LLMAuthSessionStatusFailed)
	if failed.ErrorCode == nil || *failed.ErrorCode != "cli_signin_failed" || failed.ErrorMessage == nil {
		t.Errorf("failed = %+v", failed)
	}
	submitCode(t, authed, wrong, harness.CLILoginCode).ExpectProblem(t, http.StatusConflict, "auth_code_not_expected")
	expectNothing("a wrong code")

	// The next attempt is a new one, and cancelling it removes it.
	cancelled := startSignIn(t, authed, llm.ProviderClaude, nil)
	if cancelled.Id == failed.Id {
		t.Errorf("start returned the finished attempt")
	}
	waitSignIn(t, authed, cancelled, providerhttp.LLMAuthSessionStatusAwaitingCode)
	authed.Delete(t, signInPath(cancelled)).ExpectStatus(t, http.StatusNoContent)
	authed.Get(t, signInPath(cancelled)).ExpectProblem(t, http.StatusNotFound, "not_found")
	submitCode(t, authed, cancelled, harness.CLILoginCode).ExpectProblem(t, http.StatusNotFound, "not_found")
	authed.Delete(t, signInPath(cancelled)).ExpectProblem(t, http.StatusNotFound, "not_found")
	harness.Eventually(t, "the cancelled sign-in to clean up", func() bool { return cli.Logins() == 0 })
	expectNothing("cancelling")

	// No CLI is available for Antigravity in this installation.
	unavailable := startSignIn(t, authed, llm.ProviderAntigravity, nil)
	failed = waitSignIn(t, authed, unavailable, providerhttp.LLMAuthSessionStatusFailed)
	if failed.ErrorCode == nil || *failed.ErrorCode != "provider_signin_failed" {
		t.Errorf("sign-in without a CLI = %+v", failed)
	}
}

func TestSubscriptionSignInInputErrors(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.UseCLILogin(llm.ProviderClaude)
	_, _, authed := app.BootstrapAndLogin(t)
	key := connectKey(t, authed, "openai", "sk-good", "Work")
	path := providersPath + "/" + llm.ProviderClaude + "/auth-sessions"

	authed.Post(t, path, map[string]string{"name": "a\nb"}).ExpectInvalid(t, map[string]string{"name": "invalid"})
	authed.Post(t, path, map[string]string{"connection_id": "-bad-"}).ExpectInvalid(t, map[string]string{"connection_id": "invalid"})
	authed.Post(t, path, map[string]string{"connection_id": "missing"}).ExpectProblem(t, http.StatusNotFound, "not_found")
	authed.Post(t, path, map[string]string{"connection_id": key.ID}).ExpectProblem(t, http.StatusNotFound, "not_found")
	for _, provider := range []string{"openai", "github", "unknown"} {
		authed.Post(t, providersPath+"/"+provider+"/auth-sessions", nil).ExpectProblem(t, http.StatusNotFound, "not_found")
	}

	// An attempt is visible only to the sign-in and provider that started it.
	s := startSignIn(t, authed, llm.ProviderClaude, nil)
	waitSignIn(t, authed, s, providerhttp.LLMAuthSessionStatusAwaitingCode)
	creds := harness.DefaultOwner()
	_, otherDevice := app.Login(t, creds.Email, creds.Password)
	otherDevice.Get(t, signInPath(s)).ExpectProblem(t, http.StatusNotFound, "not_found")
	submitCode(t, otherDevice, s, harness.CLILoginCode).ExpectProblem(t, http.StatusNotFound, "not_found")
	otherDevice.Delete(t, signInPath(s)).ExpectProblem(t, http.StatusNotFound, "not_found")
	wrongProvider := s
	wrongProvider.Provider = llm.ProviderAntigravity
	authed.Get(t, signInPath(wrongProvider)).ExpectProblem(t, http.StatusNotFound, "not_found")
	waitSignIn(t, authed, s, providerhttp.LLMAuthSessionStatusAwaitingCode)
}

func TestLogoutCancelsSubscriptionSignIn(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	cli := app.UseCLILogin(llm.ProviderClaude)
	_, _, authed := app.BootstrapAndLogin(t)
	creds := harness.DefaultOwner()
	_, other := app.Login(t, creds.Email, creds.Password)
	mine := startSignIn(t, authed, llm.ProviderClaude, nil)
	waitSignIn(t, authed, mine, providerhttp.LLMAuthSessionStatusAwaitingCode)
	theirs := startSignIn(t, other, llm.ProviderClaude, nil)
	waitSignIn(t, other, theirs, providerhttp.LLMAuthSessionStatusAwaitingCode)

	authed.Post(t, "/api/v1/auth/logout", nil).ExpectStatus(t, http.StatusNoContent)
	harness.Eventually(t, "the signed-out device's attempt to stop", func() bool {
		_, known := cli.SignedIn(mine.ConnectionId)
		return !known
	})
	// The other device's attempt goes on and can finish.
	submitCode(t, other, theirs, harness.CLILoginCode).ExpectStatus(t, http.StatusOK)
	waitSignIn(t, other, theirs, providerhttp.LLMAuthSessionStatusSucceeded)
}

func TestRevokedDeviceCannotFinishSubscriptionSignIn(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	cli := app.UseCLILogin(llm.ProviderClaude)
	release := cli.HoldSignIn()
	defer release()
	_, _, authed := app.BootstrapAndLogin(t)
	s := startSignIn(t, authed, llm.ProviderClaude, nil)
	waitSignIn(t, authed, s, providerhttp.LLMAuthSessionStatusAwaitingCode)
	submitCode(t, authed, s, harness.CLILoginCode).ExpectStatus(t, http.StatusOK)
	harness.Eventually(t, "the CLI to accept the code", func() bool {
		signedIn, _ := cli.SignedIn(s.ConnectionId)
		return signedIn
	})

	// Another device removes this one while the provider is still answering.
	creds := harness.DefaultOwner()
	_, other := app.Login(t, creds.Email, creds.Password)
	devices := harness.Decode[identityhttp.DeviceList](t, other.Get(t, "/api/v1/auth/sessions"), http.StatusOK).Devices
	if len(devices) != 2 {
		t.Fatalf("signed-in devices = %+v", devices)
	}
	for _, device := range devices {
		if !device.Current {
			other.Delete(t, "/api/v1/auth/sessions/"+device.Id.String()).ExpectStatus(t, http.StatusNoContent)
		}
	}
	release()

	harness.Eventually(t, "the finished login to be thrown away", func() bool { return cli.Logins() == 0 })
	if got := connectionNames(t, other, providersPath+"/connections"); len(got) != 0 {
		t.Errorf("a removed device saved %v", got)
	}
}

func TestChatGPTSignIn(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	type attempt struct {
		hostID, returnURL string
		previous          *llm.OAuthTokens
	}
	attempts := make(chan attempt, 4)
	answers := make(chan llm.OAuthTokens)
	app.ChatGPT.SetSignIn(func(ctx context.Context, hostID string, previous *llm.OAuthTokens, open llm.BrowserOpener, returnURL string) (llm.OAuthTokens, error) {
		attempts <- attempt{hostID, returnURL, previous}
		if err := open(ctx, chatGPTLoginURL); err != nil {
			return llm.OAuthTokens{}, err
		}
		select {
		case tokens := <-answers:
			return tokens, nil
		case <-ctx.Done():
			return llm.OAuthTokens{}, ctx.Err()
		}
	})
	_, _, authed := app.BootstrapAndLogin(t)
	hasURL := func(s providerhttp.LLMAuthSession) bool { return s.AuthorizeUrl != nil }

	// The browser comes back to the dashboard that started the sign-in.
	first := startSignIn(t, authed.WithHeader("Origin", app.Server.URL), "chatgpt", map[string]string{"name": "Plus"})
	got := harness.Receive(t, "the first attempt", attempts)
	if got.returnURL != app.Server.URL+"/web/signin/return" || got.hostID == "" || got.previous != nil {
		t.Errorf("first attempt = %+v", got)
	}
	waiting := pollSignIn(t, authed, first, "an authorize URL", hasURL)
	if *waiting.AuthorizeUrl != chatGPTLoginURL || waiting.WantsCode || waiting.Status != providerhttp.LLMAuthSessionStatusPending {
		t.Errorf("waiting = %+v", waiting)
	}
	// The browser finishes this flow, so there is no code to paste.
	submitCode(t, authed, first, "code").ExpectProblem(t, http.StatusConflict, "auth_code_not_expected")
	answers <- harness.ChatGPTTokens("ada")
	waitSignIn(t, authed, first, providerhttp.LLMAuthSessionStatusSucceeded)

	path := connectionsPath("chatgpt") + "/" + first.ConnectionId
	resp := authed.Get(t, path)
	conn := harness.Decode[providerhttp.ProviderConnection](t, resp, http.StatusOK)
	if conn.Name != "Plus" || conn.Status != "connected" || conn.AuthMethod != "subscription" {
		t.Errorf("connection = %s", resp.Body)
	}
	stored, err := os.ReadFile(app.DataDir.LLMStorePath())
	if err != nil {
		t.Fatal(err)
	}
	tokens := harness.ChatGPTTokens("ada")
	for _, secret := range []string{tokens.AccessToken, tokens.RefreshToken, tokens.IDToken} {
		if bytes.Contains(resp.Body, []byte(secret)) || bytes.Contains(stored, []byte(secret)) {
			t.Errorf("%s is readable in the response or the store file", secret)
		}
	}

	// Reconnecting must use the same ChatGPT account.
	again := startSignIn(t, authed, "chatgpt", map[string]string{"connection_id": conn.ID})
	got = harness.Receive(t, "the second attempt", attempts)
	if got.returnURL != "" || got.previous == nil || got.previous.Subject != tokens.Subject {
		t.Errorf("reconnect attempt = %+v", got)
	}
	answers <- harness.ChatGPTTokens("grace")
	failed := waitSignIn(t, authed, again, providerhttp.LLMAuthSessionStatusFailed)
	if failed.ErrorCode == nil || *failed.ErrorCode != "provider_connection_conflict" {
		t.Errorf("another account = %+v", failed)
	}
	if after := authed.Get(t, path); !bytes.Equal(after.Body, resp.Body) {
		t.Errorf("connection after the refused account = %s", after.Body)
	}
}

func TestChatGPTSignInErrors(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)

	// ChatGPT sends the browser to this computer, so remote clients are refused.
	for _, header := range []string{"X-Forwarded-For", "Forwarded"} {
		authed.WithHeader(header, "203.0.113.7").Post(t, providersPath+"/chatgpt/auth-sessions", nil).
			ExpectProblem(t, http.StatusForbidden, "local_server_only")
	}

	for _, tc := range []struct {
		name, url string
		err       error
		status    providerhttp.LLMAuthSessionStatus
		code      string
	}{
		{"declined in the browser", chatGPTLoginURL, chatgpt.ErrDenied, providerhttp.LLMAuthSessionStatusCancelled, "auth_session_cancelled"},
		{"no plan access", chatGPTLoginURL, llm.ErrChatGPTPlanPermission, providerhttp.LLMAuthSessionStatusFailed, "chatgpt_plan_declined"},
		{"timeout", chatGPTLoginURL, context.DeadlineExceeded, providerhttp.LLMAuthSessionStatusFailed, "auth_session_expired"},
		{"unexpected sign-in page", "https://auth.openai.com.example.test/api/accounts/authorize", nil, providerhttp.LLMAuthSessionStatusFailed, "provider_signin_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app.ChatGPT.SetSignIn(func(ctx context.Context, _ string, _ *llm.OAuthTokens, open llm.BrowserOpener, _ string) (llm.OAuthTokens, error) {
				if err := open(ctx, tc.url); err != nil {
					return llm.OAuthTokens{}, err
				}
				return harness.ChatGPTTokens("ada"), tc.err
			})
			s := startSignIn(t, authed, "chatgpt", nil)
			got := waitSignIn(t, authed, s, tc.status)
			if got.ErrorCode == nil || *got.ErrorCode != tc.code || got.ErrorMessage == nil || got.AuthorizeUrl != nil {
				t.Errorf("sign-in = %+v, want error %s", got, tc.code)
			}
			authed.WithHeader("X-Forwarded-For", "203.0.113.7").Get(t, signInPath(s)).ExpectProblem(t, http.StatusNotFound, "not_found")
		})
	}
	if got := connectionNames(t, authed, providersPath+"/connections"); len(got) != 0 {
		t.Errorf("failed sign-ins saved %v", got)
	}
}

func TestSubscriptionSignOutAndReconnect(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	cli := app.UseCLILogin(llm.ProviderClaude)
	owner, _, authed := app.BootstrapAndLogin(t)
	conn := signInWithCode(t, authed, llm.ProviderClaude)
	path := connectionPath(conn)
	status := func() string {
		t.Helper()
		return harness.Decode[providerhttp.ProviderConnection](t, authed.Get(t, path), http.StatusOK).Status
	}

	cli.FailSignOut(errors.New("CLI crashed"))
	authed.Post(t, path+"/signout", nil).ExpectProblem(t, http.StatusBadGateway, "provider_signout_failed")
	if got := status(); got != "connected" {
		t.Errorf("status after a failed sign-out = %s", got)
	}

	// An active subscription cannot be removed before it is signed out.
	profiles, err := app.LLM.ListProfiles(t.Context(), owner.Id)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range profiles {
		if err := app.LLM.DeleteProfile(t.Context(), owner.Id, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	authed.Delete(t, path).ExpectProblem(t, http.StatusConflict, "provider_connection_active")

	cli.FailSignOut(nil)
	authed.Post(t, path+"/signout", nil).ExpectStatus(t, http.StatusNoContent)
	if signedIn, _ := cli.SignedIn(conn.ID); signedIn || status() != "reconnect_required" {
		t.Errorf("after sign-out: CLI signed in = %v, status = %s", signedIn, status())
	}

	again := startSignIn(t, authed, llm.ProviderClaude, map[string]string{"connection_id": conn.ID})
	if again.ConnectionId != conn.ID {
		t.Errorf("reconnect uses connection %s, want %s", again.ConnectionId, conn.ID)
	}
	waitSignIn(t, authed, again, providerhttp.LLMAuthSessionStatusAwaitingCode)
	submitCode(t, authed, again, harness.CLILoginCode).ExpectStatus(t, http.StatusOK)
	waitSignIn(t, authed, again, providerhttp.LLMAuthSessionStatusSucceeded)
	if got := status(); got != "connected" {
		t.Errorf("status after reconnecting = %s", got)
	}

	authed.Post(t, path+"/signout", nil).ExpectStatus(t, http.StatusNoContent)
	authed.Delete(t, path).ExpectStatus(t, http.StatusNoContent)
	if cli.Logins() != 0 {
		t.Error("deleting the connection left its login directory")
	}
}

func TestChatGPTSignOutRevokesTokens(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.ChatGPT.SetSignIn(func(ctx context.Context, _ string, _ *llm.OAuthTokens, open llm.BrowserOpener, _ string) (llm.OAuthTokens, error) {
		return harness.ChatGPTTokens("ada"), open(ctx, chatGPTLoginURL)
	})
	revoked := make(chan llm.OAuthTokens, 4)
	var revokeErr error
	app.ChatGPT.SetRevoke(func(_ context.Context, current llm.OAuthTokens) error {
		revoked <- current
		return revokeErr
	})
	_, _, authed := app.BootstrapAndLogin(t)
	signIn := func(body any) providerhttp.LLMAuthSession {
		t.Helper()
		s := startSignIn(t, authed, "chatgpt", body)
		return waitSignIn(t, authed, s, providerhttp.LLMAuthSessionStatusSucceeded)
	}
	expectSignedOut := func(path string) {
		t.Helper()
		if got := harness.Receive(t, "the revocation", revoked); got.RefreshToken != harness.ChatGPTTokens("ada").RefreshToken {
			t.Errorf("revoked = %+v", got)
		}
		if got := harness.Decode[providerhttp.ProviderConnection](t, authed.Get(t, path), http.StatusOK); got.Status != "reconnect_required" {
			t.Errorf("status after sign-out = %s", got.Status)
		}
	}
	path := connectionsPath("chatgpt") + "/" + signIn(nil).ConnectionId

	authed.Post(t, path+"/signout", nil).ExpectStatus(t, http.StatusNoContent)
	expectSignedOut(path)
	// Signing out twice is harmless and has nothing left to revoke.
	authed.Post(t, path+"/signout", nil).ExpectStatus(t, http.StatusNoContent)
	if len(revoked) != 0 {
		t.Error("the second sign-out revoked again")
	}

	// The saved tokens go away even when OpenAI does not confirm the revocation.
	signIn(map[string]string{"connection_id": path[len(connectionsPath("chatgpt"))+1:]})
	revokeErr = errors.New("OpenAI unavailable")
	authed.Post(t, path+"/signout", nil).ExpectProblem(t, http.StatusBadGateway, "provider_revoke_failed")
	expectSignedOut(path)
}

func TestSignOutNeedsSubscription(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	key := connectKey(t, authed, "openai", "sk-good", "Work")
	for _, path := range []string{
		connectionPath(key),
		connectionsPath("openai") + "/missing",
		connectionsPath("openai") + "/-bad-",
		connectionsPath(llm.ProviderClaude) + "/" + key.ID,
	} {
		authed.Post(t, path+"/signout", nil).ExpectProblem(t, http.StatusNotFound, "not_found")
	}
}

func TestSubscriptionSignInRefusedDuringShutdown(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.UseCLILogin(llm.ProviderClaude)
	_, _, authed := app.BootstrapAndLogin(t)
	app.BeginShutdown()
	authed.Post(t, providersPath+"/"+llm.ProviderClaude+"/auth-sessions", nil).ExpectProblem(t, http.StatusConflict, "auth_session_busy")
}

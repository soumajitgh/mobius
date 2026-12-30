package chatgpt

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/filestore"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func testIDToken(t *testing.T, key *rsa.PrivateKey, clientID, subject, nonce string) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, identityClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: issuer, Audience: jwt.ClaimStrings{clientID}, Subject: subject,
			IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
		Nonce: nonce, Email: "chatgpt@example.org",
	})
	token.Header["kid"] = "test-key"
	raw, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func testJWKS(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"keys": []map[string]string{{
		"kid": "test-key", "kty": "RSA", "use": "sig", "alg": "RS256",
		"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e": "AQAB",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestChatGPTSignInRefreshAndReconnect(t *testing.T) {
	const clientID = "oaiapp_mobius_test"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := testJWKS(t, key)
	var authorizeQuery url.Values
	var refreshes, revocations, refreshStatus atomic.Int32
	var subject = "chatgpt-test-subject"
	client := New(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case jwksURL:
			return testResponse(200, jwks)
		case tokenURL:
			if req.Method != http.MethodPost || req.ParseForm() != nil || req.Form.Get("client_id") != clientID ||
				req.Form.Get("resource") != resource || req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
				t.Error("invalid token request")
				return testResponse(400, "{}")
			}
			switch req.Form.Get("grant_type") {
			case "authorization_code":
				digest := sha256.Sum256([]byte(req.Form.Get("code_verifier")))
				if req.Form.Get("redirect_uri") != authorizeQuery.Get("redirect_uri") || req.Form.Get("code") != "test-authorization-code" ||
					base64.RawURLEncoding.EncodeToString(digest[:]) != authorizeQuery.Get("code_challenge") {
					t.Error("token exchange is missing the correct code and PKCE parameters")
				}
				raw, err := json.Marshal(map[string]any{
					"id_token": testIDToken(t, key, clientID, subject, authorizeQuery.Get("nonce")), "scope": requestedScope,
					"access_token": "test-initial-access", "refresh_token": "test-initial-refresh", "token_type": "Bearer", "expires_in": 40,
				})
				if err != nil {
					t.Fatal(err)
				}
				return testResponse(200, string(raw))
			case "refresh_token":
				refreshes.Add(1)
				if req.Form.Get("refresh_token") != "test-initial-refresh" || req.Form.Has("scope") {
					t.Error("refresh request used the wrong token or changed its scope")
				}
				switch refreshStatus.Load() {
				case 503:
					return testResponse(503, `{"error":"temporarily_unavailable"}`)
				case 400:
					return testResponse(400, `{"error":"invalid_grant","error_reason":"refresh_token_invalidated"}`)
				}
				return testResponse(200, `{"access_token":"test-new-access","refresh_token":"test-new-refresh","token_type":"Bearer","expires_in":3600}`)
			}
		case revokeURL:
			revocations.Add(1)
			if req.ParseForm() != nil || req.Form.Get("client_id") != clientID || req.Form.Get("token") != "test-new-refresh" ||
				req.Form.Get("token_type_hint") != "refresh_token" {
				t.Error("revocation did not use the newest refresh token")
			}
			return testResponse(200, "")
		}
		t.Errorf("unexpected provider request to %s", req.URL)
		return testResponse(500, "")
	}))

	path := filepath.Join(t.TempDir(), "credentials", "providers.json")
	newStore := func() *filestore.Store {
		t.Helper()
		s, err := filestore.New(path, make([]byte, 32))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	store, secondStore := newStore(), newStore()
	service, second := llm.NewService(store, nil, client), llm.NewService(secondStore, nil, client)
	owner, other := uuid.New(), uuid.New()
	hostID := ""
	open := func(wantClientID string) llm.BrowserOpener {
		return func(ctx context.Context, authorizationURL string) error {
			address, err := url.Parse(authorizationURL)
			if err != nil || address.Scheme+"://"+address.Host+address.Path != authorizeURL {
				t.Fatal("unexpected authorization endpoint", err)
			}
			authorizeQuery = address.Query()
			q := authorizeQuery
			if q.Get("client_id") != wantClientID || q.Get("scope") != requestedScope || q.Get("resource") != resource ||
				q.Get("code_challenge_method") != "S256" || q.Get("state") == "" || q.Get("nonce") == "" ||
				!strings.HasPrefix(q.Get("ext_agent_host_id"), "urn:uuid:") ||
				!strings.HasPrefix(q.Get("redirect_uri"), "http://127.0.0.1:") {
				t.Fatal("missing required authorization parameters")
			}
			if wantClientID == dynamicClient && q.Get("agent_name_hint") != "Mobius" || wantClientID != dynamicClient && q.Has("agent_name_hint") {
				t.Fatal("app name was not limited to first registration")
			}
			if hostID != "" && hostID != q.Get("ext_agent_host_id") {
				t.Fatal("host identity changed on reconnect")
			}
			hostID = q.Get("ext_agent_host_id")
			callback := url.Values{"code": {"test-authorization-code"}, "state": {"bad-state"}}
			if wantClientID == dynamicClient {
				callback.Set("client_id", clientID)
			}
			requestCallback(t, ctx, q.Get("redirect_uri"), callback, 400)
			callback.Set("state", q.Get("state"))
			requestCallback(t, ctx, q.Get("redirect_uri"), callback, 200)
			return nil
		}
	}
	ctx := t.Context()
	metadata, err := service.ConnectChatGPT(ctx, owner, "personal", open(dynamicClient))
	if err != nil || metadata.Provider != llm.ProviderChatGPT || metadata.AuthType != llm.AuthOAuth || metadata.CreatedProfiles != 2 {
		t.Fatal("ChatGPT connection was not saved with starter profiles", metadata, err)
	}
	starters, err := service.ListProfiles(ctx, owner)
	if err != nil || len(starters) != 2 {
		t.Fatal("expected 2 ChatGPT starter profiles", starters, err)
	}
	for _, p := range starters {
		if p.Name != p.Model || p.ConnectionID != "personal" {
			t.Fatalf("unexpected ChatGPT starter profile: %+v", p)
		}
	}
	if _, err := second.ChatGPTConnection(ctx, other, "personal"); !errors.Is(err, llm.ErrChatGPTSignInRequired) {
		t.Fatal("ChatGPT OAuth connection crossed the Mobius account boundary", err)
	}
	profile := llm.Profile{ID: "planner", Name: "Planner", ConnectionID: "personal", Model: "example-model"}
	if err := service.SaveProfile(ctx, owner, profile); err != nil {
		t.Fatal(err)
	}
	resolved := make(chan error, 2)
	for _, reader := range []llm.ProfileResolver{service, second} {
		go func() {
			run, err := reader.ResolveProfile(ctx, owner, profile.ID)
			if err == nil && (run.Connection.OAuth == nil || run.Connection.OAuth.AccessToken != "test-new-access" ||
				run.Connection.OAuth.RefreshToken != "" || run.Connection.OAuth.IDToken != "") {
				err = errors.New("runtime did not receive just the renewed access token")
			}
			resolved <- err
		}()
	}
	for range 2 {
		if err := <-resolved; err != nil {
			t.Fatal(err)
		}
	}
	if refreshes.Load() != 1 {
		t.Fatalf("rotating token was exchanged %d times", refreshes.Load())
	}
	saved, err := secondStore.GetConnection(ctx, owner, "personal")
	if err != nil || saved.OAuth.RefreshToken != "test-new-refresh" || saved.OAuth.ClientID != clientID {
		t.Fatal("rotated credentials did not reach disk", err)
	}
	if err := second.SignOutChatGPT(ctx, owner, "personal"); err != nil || revocations.Load() != 1 {
		t.Fatal("sign-out did not revoke the remote session", err)
	}
	if _, err := service.ResolveProfile(ctx, owner, profile.ID); !errors.Is(err, llm.ErrChatGPTSignInRequired) {
		t.Fatal("signed-out profile remained usable", err)
	}
	subject = "different-chatgpt-subject"
	if _, err := second.ConnectChatGPT(ctx, owner, "personal", open(clientID)); !errors.Is(err, llm.ErrConnectionConflict) {
		t.Fatal("a different ChatGPT identity replaced the saved registration", err)
	}
	subject = "chatgpt-test-subject"
	reconnected, err := second.ConnectChatGPT(ctx, owner, "personal", open(clientID))
	if err != nil || reconnected.CreatedProfiles != 0 {
		t.Fatal("could not reconnect the saved account without duplicating starters", reconnected, err)
	}
	refreshStatus.Store(503)
	stillValid, err := second.ResolveProfile(ctx, owner, profile.ID)
	if err != nil || stillValid.Connection.OAuth.AccessToken != "test-initial-access" {
		t.Fatal("temporary failure discarded a valid access token", err)
	}
	saved, err = secondStore.GetConnection(ctx, owner, "personal")
	if err != nil || saved.OAuth.RefreshToken != "test-initial-refresh" {
		t.Fatal("temporary failure changed the saved refresh token", err)
	}
	refreshStatus.Store(400)
	if _, err := second.ResolveProfile(ctx, owner, profile.ID); !errors.Is(err, llm.ErrChatGPTSignInRequired) {
		t.Fatal("rejected grant did not prompt reconnection", err)
	}
	saved, err = secondStore.GetConnection(ctx, owner, "personal")
	if err != nil || saved.OAuth.AccessToken != "" || saved.OAuth.RefreshToken != "" || saved.OAuth.ClientID != clientID {
		t.Fatal("invalid grant did not clear tokens while preserving the registration", err)
	}
}

func requestCallback(t *testing.T, ctx context.Context, address string, query url.Values, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"?"+query.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("callback returned %d, want %d", res.StatusCode, want)
	}
}

func TestCallbackReturnsToMobius(t *testing.T) {
	const host, returnURL = "127.0.0.1:1234", "http://localhost:8080/web/signin/return/example"
	for query, denied := range map[string]bool{
		"state=good&code=test-code": false, "state=good&error=access_denied": true,
	} {
		completed := make(chan authorization, 1)
		handler := callbackHandler(host, "good", "oaiapp_test", returnURL, completed)
		get := func(query string) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://"+host+callbackPath+"?"+query, nil))
			return w
		}
		if w := get("state=bad&code=test-code"); w.Code != 400 || w.Header().Get("Location") != "" {
			t.Fatal("redirected a callback with a wrong state", w.Code)
		}
		if w := get(query); w.Code != 303 || w.Header().Get("Location") != returnURL {
			t.Fatal("callback did not return to Mobius", w.Code)
		}
		if result := <-completed; (result.err != nil) != denied {
			t.Fatal("unexpected authorization result", result.err)
		}
	}
}

func TestVerifyIdentityAndPlanPermission(t *testing.T) {
	const clientID = "oaiapp_test"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	wrongSigningKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := testJWKS(t, key)
	client := New(roundTripFunc(func(*http.Request) (*http.Response, error) { return testResponse(200, jwks) }))
	valid := testIDToken(t, key, clientID, "test-subject", "nonce")
	for _, test := range []struct{ name, raw, audience, nonce string }{
		{"wrong nonce", valid, clientID, "wrong"},
		{"wrong audience", valid, "another-client", "nonce"},
		{"wrong signature", testIDToken(t, wrongSigningKey, clientID, "test-subject", "nonce"), clientID, "nonce"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := client.verifyIdentity(t.Context(), test.raw, test.audience, test.nonce); !errors.Is(err, ErrInvalidIdentity) {
				t.Fatal("untrusted identity token was accepted", err)
			}
		})
	}
	identityOnly := "openid email offline_access"
	if _, err := (tokenResponse{Scope: &identityOnly}).session(llm.OAuthTokens{}); !errors.Is(err, llm.ErrChatGPTPlanPermission) {
		t.Fatal("identity-only grant was accepted for plan access", err)
	}
}

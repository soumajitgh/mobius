package restapi_test

import (
	"context"
	"errors"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
	"go.uber.org/zap"
)

// returnURLRecorder reports where a ChatGPT sign-in would send the browser.
type returnURLRecorder chan string

func (c returnURLRecorder) SignIn(_ context.Context, _ string, _ *llm.OAuthTokens, _ llm.BrowserOpener, returnURL string) (llm.OAuthTokens, error) {
	c <- returnURL
	return llm.OAuthTokens{}, errors.New("sign-in stopped by the test")
}

func (returnURLRecorder) Refresh(context.Context, llm.OAuthTokens) (llm.OAuthTokens, error) {
	return llm.OAuthTokens{}, errors.New("unexpected refresh")
}

func (returnURLRecorder) Revoke(context.Context, llm.OAuthTokens) error {
	return errors.New("unexpected revoke")
}

func TestChatGPTSignInReturnsToTheDashboard(t *testing.T) {
	f := newProjectFixture(t)
	for origin, want := range map[string]string{
		"http://localhost:5173": "http://localhost:5173/web/signin/return",
		"":                      "",
	} {
		store, err := filestore.New(filepath.Join(t.TempDir(), "credentials", "providers.json"), make([]byte, 32))
		if err != nil {
			t.Fatal(err)
		}
		recorder := make(returnURLRecorder, 1)
		journal := event.New(16)
		router := restapi.Router(t.Context(), restapi.Services{
			System:       system.New(journal, time.Now),
			Journal:      journal,
			SystemStream: restapi.NewSystemStream(journal),
			Identity:     f.users,
			LLM:          llm.NewService(store, nil, recorder),
			Logger:       zap.NewNop().Sugar(),
		})
		const authPath = "/api/v1/providers/chatgpt/auth-sessions"
		remote := httptest.NewRequest(http.MethodPost, "https://example.org"+authPath, strings.NewReader("{}"))
		remote.Header.Set("Authorization", "Bearer "+f.token)
		denied := httptest.NewRecorder()
		router.ServeHTTP(denied, remote)
		if denied.Code != http.StatusForbidden || !strings.Contains(denied.Body.String(), "local_server_only") {
			t.Fatalf("remote sign-in: %d %s", denied.Code, denied.Body)
		}
		req := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+authPath, strings.NewReader("{}"))
		req.RemoteAddr = "127.0.0.1:43210"
		req.Header.Set("Authorization", "Bearer "+f.token)
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("start sign-in from %q got %d: %s", origin, rec.Code, rec.Body)
		}
		var session providerhttp.LLMAuthSession
		if err := decodeData(rec.Body.Bytes(), &session); err != nil || session.Provider != "chatgpt" || session.ConnectionId == "" {
			t.Fatalf("unexpected sign-in session: %+v, %v", session, err)
		}
		poll := doAuthedJSON(t, router, http.MethodGet, authPath+"/"+session.Id, f.token, nil)
		if poll.Code != http.StatusOK {
			t.Fatalf("poll: %d %s", poll.Code, poll.Body)
		}
		select {
		case got := <-recorder:
			if got != want {
				t.Errorf("return URL for origin %q = %q, want %q", origin, got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the sign-in did not start")
		}
	}
}

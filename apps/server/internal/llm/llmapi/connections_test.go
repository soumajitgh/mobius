package llmapi_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/system"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/apitest"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/httpserver"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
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
	f := apitest.New(t)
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
		router := httpserver.Router(t.Context(), system.New(journal, time.Now), journal, httpserver.NewStream(journal, rest.WriteProblem),
			f.Users, llm.NewService(store, nil, recorder), nil, httpserver.Projects{}, nil, config.Config{}, zap.NewNop().Sugar())
		req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/connections/llm/chatgpt/auth-sessions", strings.NewReader("{}"))
		req.RemoteAddr = "127.0.0.1:43210"
		req.Header.Set("Authorization", "Bearer "+f.Token)
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("start sign-in from %q got %d: %s", origin, rec.Code, rec.Body)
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

package providers

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/llm"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestValidateProviderAPIKey(t *testing.T) {
	const token = "example-test-key"
	for _, test := range []struct {
		name, provider, endpoint, body string
		status                         int
		want                           error
	}{
		{"OpenAI", OpenAI, "https://api.openai.com/v1/models", "", 200, nil},
		{"Anthropic", Anthropic, "https://api.anthropic.com/v1/models?limit=1", "", 200, nil},
		{"Gemini", Gemini, "https://generativelanguage.googleapis.com/v1beta/models?pageSize=1", "", 200, nil},
		{"Gemini invalid key", Gemini, "https://generativelanguage.googleapis.com/v1beta/models?pageSize=1",
			`{"error":{"details":[{"reason":"API_KEY_INVALID"}]}}`, 400, llm.ErrProviderRejected},
		{"OpenRouter", OpenRouter, "https://openrouter.ai/api/v1/key", `{"data":{"is_management_key":false}}`, 200, nil},
		{"OpenRouter management key", OpenRouter, "https://openrouter.ai/api/v1/key",
			`{"data":{"is_management_key":true}}`, 200, llm.ErrProviderRejected},
		{"redirect", OpenAI, "https://api.openai.com/v1/models", "", 302, llm.ErrProviderUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := NewValidator(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.String() != test.endpoint {
					t.Fatalf("unexpected request method or destination: %s %s", req.Method, req.URL)
				}
				if test.provider == Gemini {
					if req.Header.Get("x-goog-api-key") != token || req.Header.Get("Authorization") != "" {
						t.Fatal("Gemini authorization headers do not match")
					}
				} else if req.Header.Get("Authorization") != "Bearer "+token || req.Header.Get("x-goog-api-key") != "" {
					t.Fatal("bearer authorization headers do not match")
				}
				if test.provider == Anthropic && req.Header.Get("anthropic-version") != "2026-10-21" {
					t.Fatal("Anthropic version header is missing")
				}
				return &http.Response{
					StatusCode: test.status,
					Header:     http.Header{"Location": {"https://example.invalid/redirect"}},
					Body:       io.NopCloser(strings.NewReader(test.body)),
				}, nil
			}))
			if err := p.ValidateAPIKey(t.Context(), test.provider, token); !errors.Is(err, test.want) {
				t.Fatalf("validation returned %v, want %v", err, test.want)
			}
		})
	}
}

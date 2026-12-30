package providers

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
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
		{"Anthropic", Anthropic, "https://api.anthropic.com/v1/models?limit=100", "", 200, nil},
		{"Gemini", Gemini, "https://generativelanguage.googleapis.com/v1beta/models?pageSize=100", "", 200, nil},
		{"Gemini invalid key", Gemini, "https://generativelanguage.googleapis.com/v1beta/models?pageSize=100",
			`{"error":{"details":[{"reason":"API_KEY_INVALID"}]}}`, 400, llm.ErrProviderRejected},
		{"OpenRouter", OpenRouter, "https://openrouter.ai/api/v1/key", `{"data":{"is_management_key":false}}`, 200, nil},
		{"OpenRouter management key", OpenRouter, "https://openrouter.ai/api/v1/key",
			`{"data":{"is_management_key":true}}`, 200, llm.ErrProviderRejected},
		{"redirect", OpenAI, "https://api.openai.com/v1/models", "", 302, llm.ErrProviderUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := NewValidator(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if test.provider == OpenRouter && req.URL.String() == openRouterModelsURL {
					if req.Header.Get("Authorization") != "Bearer "+token {
						t.Fatal("OpenRouter model request missing bearer authorization")
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[]}`))}, nil
				}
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
			if _, err := p.ValidateAPIKey(t.Context(), test.provider, token); !errors.Is(err, test.want) {
				t.Fatalf("validation returned %v, want %v", err, test.want)
			}
		})
	}
}

func TestModelDiscovery(t *testing.T) {
	for _, tc := range []struct {
		provider, first, second, cursor string
		want                            []string
	}{
		{OpenAI, `{"data":[{"id":"gpt-5-mini"}]}`, "", "", []string{"gpt-5-mini"}},
		{Anthropic, `{"data":[{"id":"one"}],"has_more":true,"last_id":"one"}`, `{"data":[{"id":"two"}]}`, "after_id=one", []string{"one", "two"}},
		{Gemini, `{"models":[{"name":"models/embed","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"next"}`, `{"models":[{"name":"models/gemini-2.5-flash","supportedGenerationMethods":["generateContent"]}]}`, "pageToken=next", []string{"gemini-2.5-flash"}},
		{OpenRouter, `{"data":{"is_management_key":false}}`, `{"data":[{"id":"anthropic/claude-sonnet-4.6"}]}`, "", []string{"anthropic/claude-sonnet-4.6"}},
		{Anthropic, `{"data":[{"id":"one"}],"has_more":true,"last_id":"one"}`, "invalid", "after_id=one", []string{"one"}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			calls := 0
			validator := NewValidator(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				body := tc.first
				if calls > 1 {
					if calls > 2 || tc.second == "" || !strings.Contains(req.URL.RawQuery, tc.cursor) {
						t.Fatalf("unexpected pagination %v", req.URL)
					}
					body = tc.second
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}))
			models, err := validator.ValidateAPIKey(t.Context(), tc.provider, "test-key")
			if err != nil || !slices.Equal(models, tc.want) {
				t.Fatalf("models %v, error %v", models, err)
			}
		})
	}
}

func TestPartialCatalogCannotConfirmRemoval(t *testing.T) {
	validator := NewValidator(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"data":[{"id":"one"}],"has_more":true,"last_id":"one"}`
		if req.URL.Query().Has("after_id") {
			body = "invalid"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	_, err := validator.ListConnectionModels(t.Context(), llm.Connection{Metadata: llm.ConnectionMetadata{Provider: Anthropic}, APIKey: "test"})
	if !errors.Is(err, llm.ErrProviderUnavailable) {
		t.Fatal(err)
	}
}

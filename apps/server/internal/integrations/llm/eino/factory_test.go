package eino

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers"
)

func testStore(t *testing.T) *filestore.Store {
	t.Helper()
	store, err := filestore.New(filepath.Join(t.TempDir(), "credentials", "providers.json"), bytes.Repeat([]byte{42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func testResponse(req *http.Request, kind, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {kind}},
		Body: io.NopCloser(strings.NewReader(body)), Request: req,
	}
}

func TestFactoryUsesSavedProviderSettings(t *testing.T) {
	const completion = `{"choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}]}`
	for _, tc := range []struct {
		provider, baseURL, host, path, authHeader, auth, response, tokenOption string
	}{
		{providers.OpenAI, "", "api.openai.com", "/v1/chat/completions", "Authorization", "Bearer test-key", completion, "max_completion_tokens"},
		{providers.Anthropic, "", "api.anthropic.com", "/v1/messages", "X-Api-Key", "test-key",
			`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":1}}`, "max_tokens"},
		{providers.Gemini, "", "generativelanguage.googleapis.com", "/v1/models/test-model:generateContent", "X-Goog-Api-Key", "test-key",
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}]}`, "maxOutputTokens"},
		{providers.OpenRouter, "", "openrouter.ai", "/api/v1/chat/completions", "Authorization", "Bearer test-key", completion, "max_completion_tokens"},
		{llm.ProviderOpenAICompatible, "https://custom.example/llm/v1", "custom.example", "/llm/v1/chat/completions", "Authorization", "Bearer test-key", completion, "max_tokens"},
		{llm.ProviderOllama, "", "127.0.0.1:11434", "/api/chat", "Authorization", "",
			`{"model":"test-model","message":{"role":"assistant","content":"hello"},"done":true}`, "num_predict"},
		{llm.ProviderOllama, "https://ollama.example", "ollama.example", "/api/chat", "Authorization", "Bearer test-key",
			`{"model":"test-model","message":{"role":"assistant","content":"hello"},"done":true}`, "num_predict"},
	} {
		t.Run(tc.host, func(t *testing.T) {
			ctx := t.Context()
			store := testStore(t)
			owner := uuid.New()
			connection := llm.Connection{
				Metadata: llm.ConnectionMetadata{ID: "connection", Provider: tc.provider, AuthType: llm.AuthAPIKey},
				BaseURL:  tc.baseURL, APIKey: "test-key",
			}
			if tc.auth == "" {
				connection.Metadata.AuthType, connection.APIKey = llm.AuthNone, ""
			}
			if err := store.SaveConnection(ctx, owner, connection); err != nil {
				t.Fatal(err)
			}
			profile := llm.Profile{
				ID: "profile", Name: "Test", ConnectionID: "connection", Model: "test-model",
				Temperature: new(0.0), MaxOutputTokens: 128,
			}
			if tc.provider != llm.ProviderOllama {
				profile.Thinking = "high"
			}
			service := llm.NewService(store, nil, nil)
			if err := service.SaveProfile(ctx, owner, profile); err != nil {
				t.Fatal(err)
			}
			factory := NewFactory(service, owner)
			factory.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != tc.host || req.URL.Path != tc.path || req.Header.Get(tc.authHeader) != tc.auth {
					t.Errorf("unexpected provider URL or credential header: %s", req.URL)
				}
				var body map[string]any
				if err := readRequestJSON(req, &body); err != nil {
					return nil, err
				}
				options := body
				switch tc.provider {
				case providers.Gemini:
					options, _ = body["generationConfig"].(map[string]any)
				case llm.ProviderOllama:
					options, _ = body["options"].(map[string]any)
				}
				switch tc.provider {
				case providers.OpenAI, llm.ProviderOpenAICompatible:
					if body["reasoning_effort"] != "high" {
						t.Errorf("missing reasoning effort: %v", body)
					}
				case providers.Gemini:
					thinking, _ := options["thinkingConfig"].(map[string]any)
					if thinking["thinkingLevel"] != "HIGH" {
						t.Errorf("missing Gemini thinking level: %v", options)
					}
				case providers.Anthropic:
					output, _ := body["output_config"].(map[string]any)
					if output["effort"] != "high" {
						t.Errorf("missing Claude effort: %v", body)
					}
				case providers.OpenRouter:
					reasoning, _ := body["reasoning"].(map[string]any)
					if reasoning["effort"] != "high" {
						t.Errorf("missing OpenRouter effort: %v", body)
					}
				}
				if tc.provider != providers.Gemini && body["model"] != profile.Model {
					t.Errorf("wrong model: %v", body["model"])
				}
				if options["temperature"] != float64(0) || options[tc.tokenOption] != float64(128) {
					t.Errorf("wrong inference settings: %v", options)
				}
				return testResponse(req, "application/json", tc.response), nil
			})
			chat, err := factory.Create(ctx, profile.ID)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := chat.Generate(ctx, []*schema.Message{schema.UserMessage("hi")})
			if err != nil {
				t.Fatal(err)
			}
			if msg.Content != "hello" {
				t.Fatalf("unexpected response: %v", msg)
			}
			if _, err := NewFactory(service, uuid.New()).Create(ctx, profile.ID); !errors.Is(err, llm.ErrNotFound) {
				t.Fatalf("cross-owner profile lookup returned %v", err)
			}
		})
	}
}

func TestFactoryOpenAIToolCalling(t *testing.T) {
	ctx := t.Context()
	store := testStore(t)
	owner := uuid.New()
	if err := store.SaveConnection(ctx, owner, llm.Connection{
		Metadata: llm.ConnectionMetadata{ID: "connection", Provider: providers.OpenAI, AuthType: llm.AuthAPIKey},
		APIKey:   "test-key",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveProfile(ctx, owner, llm.Profile{ID: "profile", Name: "Test", ConnectionID: "connection", Model: "test-model"}); err != nil {
		t.Fatal(err)
	}
	factory := NewFactory(llm.NewService(store, nil, nil), owner)
	factory.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body struct {
			Tools []struct {
				Function struct{ Name string }
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		req.Body.Close()
		if len(body.Tools) != 1 || body.Tools[0].Function.Name != "lookup" {
			t.Errorf("tool binding missing from request: %+v", body.Tools)
		}
		return testResponse(req, "application/json", `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`), nil
	})
	chat, err := factory.Create(ctx, "profile")
	if err != nil {
		t.Fatal(err)
	}
	chat, err = chat.WithTools([]*schema.ToolInfo{{Name: "lookup", Desc: "Look up a value", ParamsOneOf: schema.NewParamsOneOfByParams(nil)}})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := chat.Generate(ctx, []*schema.Message{schema.UserMessage("use lookup")})
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].ID != "call_1" || msg.ToolCalls[0].Function.Name != "lookup" {
		t.Fatalf("unexpected tool calls: %+v", msg.ToolCalls)
	}
}

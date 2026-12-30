package eino

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	openaischema "github.com/cloudwego/eino/schema/openai"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

// CreateChatGPT initializes the Responses model for a ChatGPT OAuth profile.
// It can be supplied to Eino's TypedChatModelAgent with AgenticMessage.
func (f *Factory) CreateChatGPT(ctx context.Context, profileID string) (model.AgenticModel, error) {
	resolved, err := f.resolve(ctx, profileID)
	if err != nil {
		return nil, err
	}
	if _, err := chatGPTAccessToken(resolved.Connection); err != nil {
		return nil, err
	}
	p := resolved.Profile
	if p.Temperature != nil || p.MaxOutputTokens != 0 {
		return nil, fmt.Errorf("%w: ChatGPT plan usage requires default inference settings", llm.ErrInvalidProfile)
	}

	client := *f.client
	client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.String() != openAIBaseURL+"/responses" {
			req.Body.Close()
			return nil, llm.ErrInvalidConnection
		}
		var body map[string]json.RawMessage
		if err := readRequestJSON(req, &body); err != nil {
			return nil, err
		}
		if p.Thinking != "" {
			reasoning, err := json.Marshal(map[string]string{"effort": p.Thinking})
			if err != nil {
				return nil, err
			}
			body["reasoning"] = reasoning
		}
		if err := applyChatGPTRequirements(body); err != nil {
			return nil, err
		}
		// Resolve each request through the service so it can refresh the token and
		// honor sign-out, including between tool calls in one agent run.
		current, err := f.resolve(req.Context(), profileID)
		if err != nil {
			return nil, err
		}
		if current.Connection.Metadata.ID != p.ConnectionID {
			return nil, llm.ErrConnectionConflict
		}
		token, err := chatGPTAccessToken(current.Connection)
		if err != nil {
			return nil, err
		}
		req = req.Clone(req.Context())
		req.Header.Set("Authorization", "Bearer "+token)
		if err := setRequestJSON(req, body); err != nil {
			return nil, err
		}
		return f.transport().RoundTrip(req)
	})

	responses, err := agenticopenai.NewResponsesModel(ctx, &agenticopenai.ResponsesConfig{
		BaseURL: openAIBaseURL, HTTPClient: &client, Model: p.Model, MaxRetries: new(0),
		ExtraFields: map[string]any{"include": []string{"reasoning.encrypted_content"}},
	})
	if err != nil {
		return nil, err
	}
	return &chatGPTModel{responses: responses}, nil
}

func chatGPTAccessToken(c llm.Connection) (string, error) {
	if c.Metadata.Provider != llm.ProviderChatGPT || c.Metadata.AuthType != llm.AuthOAuth || c.APIKey != "" {
		return "", llm.ErrInvalidConnection
	}
	if c.Metadata.NeedsSignIn || c.OAuth == nil || !llm.ValidToken(c.OAuth.AccessToken) {
		return "", llm.ErrChatGPTSignInRequired
	}
	return c.OAuth.AccessToken, nil
}

// The public ChatGPT plan endpoint accepts a restricted subset of Responses
// requests. Eino still serializes messages and handles all response events.
func applyChatGPTRequirements(body map[string]json.RawMessage) error {
	for _, field := range []string{
		"background", "conversation", "max_output_tokens", "max_tool_calls", "metadata",
		"moderation", "multi_agent", "prompt", "prompt_cache_retention", "safety_identifier",
		"temperature", "top_logprobs", "top_p", "truncation", "user", "previous_response_id",
	} {
		if _, present := body[field]; present {
			return fmt.Errorf("ChatGPT plan usage does not support %s", field)
		}
	}
	body["store"] = json.RawMessage("false")
	body["stream"] = json.RawMessage("true")
	if input, ok := body["input"]; ok {
		var items []map[string]json.RawMessage
		if err := json.Unmarshal(input, &items); err != nil {
			return err
		}
		for _, item := range items {
			if string(item["role"]) == `"system"` {
				item["role"] = json.RawMessage(`"developer"`)
			}
		}
		updated, err := json.Marshal(items)
		if err != nil {
			return err
		}
		body["input"] = updated
	}
	if rawTools, ok := body["tools"]; ok {
		var tools []struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(rawTools, &tools); err != nil {
			return err
		}
		for _, tool := range tools {
			if tool.Type != "function" {
				return errors.New("ChatGPT plan models support local function tools")
			}
		}
		if len(tools) > 0 {
			namespace, err := json.Marshal([]struct {
				Type        string          `json:"type"`
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Tools       json.RawMessage `json:"tools"`
			}{{"namespace", "mobius", "Local Mobius tools", rawTools}})
			if err != nil {
				return err
			}
			body["tools"] = namespace
		}
	}
	return nil
}

type chatGPTModel struct {
	responses *agenticopenai.ResponsesModel
}

func (m *chatGPTModel) Generate(ctx context.Context, in []*schema.AgenticMessage, opts ...model.Option) (*schema.AgenticMessage, error) {
	reader, err := m.Stream(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	var chunks []*schema.AgenticMessage
	for {
		chunk, err := reader.Recv()
		if errors.Is(err, io.EOF) {
			return schema.ConcatAgenticMessages(chunks)
		}
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, chunk)
	}
}

func (m *chatGPTModel) Stream(ctx context.Context, in []*schema.AgenticMessage, opts ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	upstream, err := m.responses.Stream(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	reader, writer := schema.Pipe[*schema.AgenticMessage](1)
	go func() {
		defer upstream.Close()
		defer writer.Close()
		completed := false
		for {
			chunk, err := upstream.Recv()
			if errors.Is(err, io.EOF) {
				if !completed {
					writer.Send(nil, io.ErrUnexpectedEOF)
				}
				return
			}
			if err != nil {
				writer.Send(nil, err)
				return
			}
			if meta := chunk.ResponseMeta; meta != nil && meta.OpenAIExtension != nil {
				switch meta.OpenAIExtension.Status {
				case openaischema.ResponseStatusCompleted:
					completed = true
				case openaischema.ResponseStatusIncomplete, openaischema.ResponseStatusFailed:
					writer.Send(nil, fmt.Errorf("ChatGPT response %s", meta.OpenAIExtension.Status))
					return
				}
			}
			if writer.Send(chunk, nil) {
				return
			}
		}
	}()
	return reader, nil
}

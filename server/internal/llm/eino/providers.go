package eino

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino-ext/components/model/gemini"
	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino-ext/components/model/openrouter"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"google.golang.org/genai"
)

const openAIBaseURL = "https://api.openai.com/v1"

func (f *Factory) newOpenAI(ctx context.Context, p llm.Profile, c llm.Connection) (*openai.ChatModel, error) {
	cfg := &openai.ChatModelConfig{
		BaseURL: openAIBaseURL, APIKey: c.APIKey, HTTPClient: f.client,
		Model: p.Model, Temperature: temperature(p), MaxCompletionTokens: maxTokens(p),
	}
	if c.Metadata.Provider == llm.ProviderOpenAICompatible {
		cfg.BaseURL = c.BaseURL
		cfg.MaxTokens, cfg.MaxCompletionTokens = cfg.MaxCompletionTokens, nil
	}
	return openai.NewChatModel(ctx, cfg)
}

func (f *Factory) newClaude(ctx context.Context, p llm.Profile, key string) (*claude.ChatModel, error) {
	if p.Temperature != nil && *p.Temperature > 1 {
		return nil, fmt.Errorf("%w: Claude temperature must be at most 1", llm.ErrInvalidProfile)
	}
	// Anthropic requires a request limit even when the profile leaves it unset.
	limit := p.MaxOutputTokens
	if limit == 0 {
		limit = 4096
	}
	return claude.NewChatModel(ctx, &claude.Config{
		BaseURL: new("https://api.anthropic.com"), APIKey: key, HTTPClient: f.client,
		Model: p.Model, Temperature: temperature(p), MaxTokens: limit,
	})
}

func (f *Factory) newGemini(ctx context.Context, p llm.Profile, key string) (*gemini.ChatModel, error) {
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		Backend: genai.BackendGeminiAPI, APIKey: key, HTTPClient: f.client,
		HTTPOptions: genai.HTTPOptions{BaseURL: "https://generativelanguage.googleapis.com"},
	})
	if err != nil {
		return nil, err
	}
	return gemini.NewChatModel(ctx, &gemini.Config{
		Client: client, Model: p.Model, Temperature: temperature(p), MaxTokens: maxTokens(p),
	})
}

func (f *Factory) newOpenRouter(ctx context.Context, p llm.Profile, key string) (*openrouter.ChatModel, error) {
	return openrouter.NewChatModel(ctx, &openrouter.Config{
		APIKey: key, HTTPClient: f.client, Model: p.Model,
		Temperature: temperature(p), MaxCompletionTokens: maxTokens(p),
	})
}

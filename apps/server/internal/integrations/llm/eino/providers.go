package eino

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino-ext/components/model/gemini"
	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino-ext/components/model/openrouter"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"google.golang.org/genai"
)

const openAIBaseURL = "https://api.openai.com/v1"

func (f *Factory) newOpenAI(ctx context.Context, p llm.Profile, c llm.Connection) (*openai.ChatModel, error) {
	cfg := &openai.ChatModelConfig{
		ReasoningEffort: openai.ReasoningEffortLevel(p.Thinking), BaseURL: openAIBaseURL, APIKey: c.APIKey, HTTPClient: f.client,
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
	cfg := &claude.Config{
		BaseURL: new("https://api.anthropic.com"), APIKey: key, HTTPClient: f.client,
		Model: p.Model, Temperature: temperature(p), MaxTokens: limit,
	}
	if p.Thinking != "" {
		cfg.AdditionalRequestFields = map[string]any{"thinking": map[string]string{"type": "adaptive"}, "output_config": map[string]string{"effort": p.Thinking}}
	}
	return claude.NewChatModel(ctx, cfg)
}

func (f *Factory) newGemini(ctx context.Context, p llm.Profile, key string) (*gemini.ChatModel, error) {
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		Backend: genai.BackendGeminiAPI, APIKey: key, HTTPClient: f.client,
		HTTPOptions: genai.HTTPOptions{BaseURL: "https://generativelanguage.googleapis.com"},
	})
	if err != nil {
		return nil, err
	}
	cfg := &gemini.Config{
		Client: client, Model: p.Model, Temperature: temperature(p), MaxTokens: maxTokens(p),
	}
	if budget, ok := p.GeminiThinkingBudget(); ok {
		cfg.ThinkingConfig = &genai.ThinkingConfig{ThinkingBudget: &budget}
	} else if p.Thinking != "" {
		cfg.ThinkingConfig = &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevel(strings.ToUpper(p.Thinking))}
	}
	return gemini.NewChatModel(ctx, cfg)
}

func (f *Factory) newOpenRouter(ctx context.Context, p llm.Profile, key string) (*openrouter.ChatModel, error) {
	cfg := &openrouter.Config{
		APIKey: key, HTTPClient: f.client, Model: p.Model,
		Temperature: temperature(p), MaxCompletionTokens: maxTokens(p),
	}
	if p.Thinking != "" {
		cfg.Reasoning = &openrouter.Reasoning{Effort: openrouter.Effort(p.Thinking)}
	}
	return openrouter.NewChatModel(ctx, cfg)
}

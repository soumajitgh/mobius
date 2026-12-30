// Package eino constructs Eino models from a Mobius account's saved LLM profiles.
package eino

import (
	"context"
	"errors"
	"net/http"

	"github.com/cloudwego/eino/components/model"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers"
)

var ErrResponsesModelRequired = errors.New("ChatGPT OAuth profiles require CreateChatGPT")

// Factory is bound to an owner ID provided by a trusted caller.
type Factory struct {
	resolver llm.ProfileResolver
	ownerID  uuid.UUID
	client   *http.Client
}

func NewFactory(resolver llm.ProfileResolver, ownerID uuid.UUID) *Factory {
	return &Factory{
		resolver: resolver,
		ownerID:  ownerID,
		client: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Create initializes a tool-capable chat interface. Tool support for an
// individual model ID is determined by the provider.
func (f *Factory) Create(ctx context.Context, profileID string) (model.ToolCallingChatModel, error) {
	resolved, err := f.resolve(ctx, profileID)
	if err != nil {
		return nil, err
	}
	p, c := resolved.Profile, resolved.Connection
	if c.Metadata.Provider == llm.ProviderChatGPT {
		return nil, ErrResponsesModelRequired
	}
	if !llm.ValidConnection(c) || (c.Metadata.AuthType != llm.AuthAPIKey &&
		!(c.Metadata.Provider == llm.ProviderOllama && c.Metadata.AuthType == llm.AuthNone)) {
		return nil, llm.ErrInvalidConnection
	}

	var chat model.ToolCallingChatModel
	switch c.Metadata.Provider {
	case providers.OpenAI, llm.ProviderOpenAICompatible:
		chat, err = f.newOpenAI(ctx, p, c)
	case providers.Anthropic:
		chat, err = f.newClaude(ctx, p, c.APIKey)
	case providers.Gemini:
		chat, err = f.newGemini(ctx, p, c.APIKey)
	case providers.OpenRouter:
		chat, err = f.newOpenRouter(ctx, p, c.APIKey)
	case llm.ProviderOllama:
		chat, err = f.newOllama(ctx, p, c)
	default:
		return nil, llm.ErrUnsupportedProvider
	}
	if err != nil {
		return nil, err
	}
	return chat, nil
}

func (f *Factory) resolve(ctx context.Context, profileID string) (llm.ResolvedProfile, error) {
	if f.ownerID == uuid.Nil || !llm.ValidID(profileID) {
		return llm.ResolvedProfile{}, llm.ErrInvalidProfile
	}
	if f.resolver == nil {
		return llm.ResolvedProfile{}, llm.ErrProviderUnavailable
	}
	return f.resolver.ResolveProfile(ctx, f.ownerID, profileID)
}

func temperature(p llm.Profile) *float32 {
	if p.Temperature == nil {
		return nil
	}
	return new(float32(*p.Temperature))
}

func maxTokens(p llm.Profile) *int {
	if p.MaxOutputTokens == 0 {
		return nil
	}
	return new(p.MaxOutputTokens)
}

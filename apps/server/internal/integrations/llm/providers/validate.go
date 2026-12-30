package providers

import (
	"context"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

type keyCheck struct {
	url     string
	headers http.Header
	result  func(*http.Response) error
}

var providerChecks = map[string]func(string) keyCheck{
	OpenAI:     openAIKeyCheck,
	Anthropic:  anthropicKeyCheck,
	Gemini:     geminiKeyCheck,
	OpenRouter: openRouterKeyCheck,
}

func (v *Validator) ValidateAPIKey(ctx context.Context, provider, key string) ([]string, error) {
	return v.validate(ctx, provider, key, false)
}

func (v *Validator) validate(ctx context.Context, provider, key string, requireComplete bool) ([]string, error) {
	providerCheck, ok := providerChecks[provider]
	if !ok {
		return nil, llm.ErrUnsupportedProvider
	}
	check := providerCheck(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, check.url, nil)
	if err != nil {
		return nil, llm.ErrProviderUnavailable
	}
	req.Header = check.headers
	res, err := v.client.Do(req)
	if err != nil {
		return nil, llm.ErrProviderUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, llm.ErrProviderRejected
	}
	if check.result != nil {
		if err := check.result(res); err != nil {
			return nil, err
		}
		if provider == OpenRouter {
			models, _ := v.listModels(ctx, OpenRouter, openRouterModelsURL, key)
			return models, nil
		}
	}
	if err := keyStatus(res); err != nil {
		return nil, err
	}
	models, err := v.catalog(ctx, provider, req, res)
	if requireComplete {
		return models, err
	}
	return models, nil
}

func keyStatus(res *http.Response) error {
	if res.StatusCode == http.StatusOK {
		return nil
	}
	return llm.ErrProviderUnavailable
}

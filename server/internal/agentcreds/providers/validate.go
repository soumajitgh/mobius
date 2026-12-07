package providers

import (
	"context"
	"net/http"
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

func (m *Manager) validateAPIKey(ctx context.Context, provider, key string) error {
	providerCheck, ok := providerChecks[provider]
	if !ok {
		return ErrUnsupported
	}
	check := providerCheck(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, check.url, nil)
	if err != nil {
		return ErrUnavailable
	}
	req.Header = check.headers
	res, err := m.client.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return ErrRejected
	}
	if check.result != nil {
		return check.result(res)
	}
	return keyStatus(res)
}

func keyStatus(res *http.Response) error {
	if res.StatusCode == http.StatusOK {
		return nil
	}
	return ErrUnavailable
}

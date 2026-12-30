package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

type modelPage struct {
	Data   []struct{ ID string }
	Models []struct {
		Name                       string
		SupportedGenerationMethods []string
	}
	HasMore       bool   `json:"has_more"`
	LastID        string `json:"last_id"`
	NextPageToken string
}

// catalog reads the authenticated response and follows bounded, same-endpoint pagination.
func (v *Validator) catalog(ctx context.Context, provider string, req *http.Request, res *http.Response) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	models := make([]string, 0)
	for page := 0; page < 5; page++ {
		var data modelPage
		err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&data)
		if page > 0 {
			res.Body.Close()
		}
		if err != nil || (data.Data == nil && data.Models == nil) {
			break
		}
		for _, m := range data.Data {
			models = append(models, m.ID)
		}
		for _, m := range data.Models {
			if slices.Contains(m.SupportedGenerationMethods, "generateContent") {
				models = append(models, strings.TrimPrefix(m.Name, "models/"))
			}
		}
		query := req.URL.Query()
		switch {
		case provider == Anthropic && data.HasMore:
			if data.LastID == "" {
				return models, llm.ErrProviderUnavailable
			}
			query.Set("after_id", data.LastID)
		case provider == Gemini && data.NextPageToken != "":
			query.Set("pageToken", data.NextPageToken)
		default:
			return models, nil
		}
		if page == 4 || query.Encode() == req.URL.RawQuery {
			break
		}
		req = req.Clone(ctx)
		req.URL.RawQuery = query.Encode()
		res, err = v.client.Do(req)
		if err != nil {
			break
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			break
		}
	}
	return models, llm.ErrProviderUnavailable
}

const openRouterModelsURL = "https://openrouter.ai/api/v1/models/user"

func (v *Validator) ListConnectionModels(ctx context.Context, c llm.Connection) ([]string, error) {
	var endpoint string
	switch c.Metadata.Provider {
	case OpenRouter:
		endpoint = openRouterModelsURL
	case llm.ProviderOpenAICompatible:
		endpoint = strings.TrimRight(c.BaseURL, "/") + "/models"
	case llm.ProviderOllama:
		base := strings.TrimSuffix(strings.TrimRight(c.BaseURL, "/"), "/v1")
		if base == "" {
			base = "http://localhost:11434"
		}
		endpoint = base + "/v1/models"
	case llm.ProviderChatGPT:
		return nil, nil
	default:
		return v.validate(ctx, c.Metadata.Provider, c.APIKey, true)
	}
	return v.listModels(ctx, c.Metadata.Provider, endpoint, c.APIKey)
}

func (v *Validator) listModels(ctx context.Context, provider, endpoint, apiKey string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, llm.ErrProviderUnavailable
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	res, err := v.client.Do(req)
	if err != nil {
		return nil, llm.ErrProviderUnavailable
	}
	defer res.Body.Close()
	if err := keyStatus(res); err != nil {
		return nil, err
	}
	return v.catalog(ctx, provider, req, res)
}

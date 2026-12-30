package providers

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

const OpenRouter = "openrouter"

func openRouterKeyCheck(key string) keyCheck {
	return keyCheck{
		url:     "https://openrouter.ai/api/v1/key",
		headers: http.Header{"Authorization": {"Bearer " + key}},
		result:  openRouterKeyResult,
	}
}

func openRouterKeyResult(res *http.Response) error {
	if res.StatusCode != http.StatusOK {
		return llm.ErrProviderUnavailable
	}
	var result struct {
		Data *struct {
			Management   bool `json:"is_management_key"`
			Provisioning bool `json:"is_provisioning_key"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<10)).Decode(&result); err != nil || result.Data == nil {
		return llm.ErrProviderUnavailable
	}
	if result.Data.Management || result.Data.Provisioning {
		return llm.ErrProviderRejected
	}
	return nil
}

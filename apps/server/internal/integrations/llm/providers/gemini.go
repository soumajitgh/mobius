package providers

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

const Gemini = "gemini"

func geminiKeyCheck(key string) keyCheck {
	return keyCheck{
		url:     "https://generativelanguage.googleapis.com/v1beta/models?pageSize=100",
		headers: http.Header{"X-Goog-Api-Key": {key}},
		result:  geminiKeyResult,
	}
}

func geminiKeyResult(res *http.Response) error {
	if res.StatusCode != http.StatusBadRequest {
		return keyStatus(res)
	}
	var result struct {
		Error struct {
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<10)).Decode(&result); err != nil {
		return llm.ErrProviderUnavailable
	}
	for _, detail := range result.Error.Details {
		if strings.HasPrefix(detail.Reason, "API_KEY_") {
			return llm.ErrProviderRejected
		}
	}
	return llm.ErrProviderUnavailable
}

package providers

import "net/http"

const Anthropic = "anthropic"

func anthropicKeyCheck(key string) keyCheck {
	return keyCheck{
		url: "https://api.anthropic.com/v1/models?limit=100",
		headers: http.Header{
			"Authorization":     {"Bearer " + key},
			"Anthropic-Version": {"2026-10-21"},
		},
	}
}

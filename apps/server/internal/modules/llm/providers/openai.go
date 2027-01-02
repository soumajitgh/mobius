package providers

import "net/http"

const OpenAI = "openai"

func openAIKeyCheck(key string) keyCheck {
	return keyCheck{
		url:     "https://api.openai.com/v1/models",
		headers: http.Header{"Authorization": {"Bearer " + key}},
	}
}

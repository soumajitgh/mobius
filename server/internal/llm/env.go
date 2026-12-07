package llm

import (
	"errors"
	"fmt"
	"strings"
)

const APIKeyOwnerEnv = "MOBIUS_LLM_OWNER_EMAIL"

type EnvironmentKeys struct {
	OwnerEmail  string
	Connections []Connection `json:"-"`
}

// LoadEnvironmentKeys builds the desired startup configuration from trusted server variables.
func LoadEnvironmentKeys(lookup func(string) (string, bool)) (EnvironmentKeys, error) {
	var config EnvironmentKeys
	for _, spec := range []struct{ provider, name, key, endpoint string }{
		{"openai", "OpenAI Platform", "OPENAI_API_KEY", ""},
		{"anthropic", "Anthropic", "ANTHROPIC_API_KEY", ""},
		{"gemini", "Google Gemini", "GEMINI_API_KEY", ""},
		{"openrouter", "OpenRouter", "OPENROUTER_API_KEY", ""},
		{ProviderOllama, "Ollama", "OLLAMA_API_KEY", "OLLAMA_BASE_URL"},
	} {
		key, _ := lookup(spec.key)
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if !ValidToken(key) {
			return EnvironmentKeys{}, fmt.Errorf("%s contains an invalid API key", spec.key)
		}
		c := Connection{
			Metadata: ConnectionMetadata{ID: "env-" + spec.provider, Name: spec.name + " (environment)", Provider: spec.provider, AuthType: AuthAPIKey},
			APIKey:   key,
		}
		if spec.endpoint != "" {
			url, _ := lookup(spec.endpoint)
			c.BaseURL = strings.TrimSpace(url)
		}
		if !ValidConnection(c) || (spec.endpoint != "" && c.BaseURL == "") {
			return EnvironmentKeys{}, fmt.Errorf("%s must be an HTTP or HTTPS base URL when %s is set", spec.endpoint, spec.key)
		}
		config.Connections = append(config.Connections, c)
	}
	email, _ := lookup(APIKeyOwnerEnv)
	config.OwnerEmail = strings.ToLower(strings.TrimSpace(email))
	if len(config.Connections) != 0 && config.OwnerEmail == "" {
		return EnvironmentKeys{}, errors.New(APIKeyOwnerEnv + " is required when provider API keys are configured")
	}
	return config, nil
}

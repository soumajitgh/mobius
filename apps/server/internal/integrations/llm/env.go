package llm

import (
	"fmt"
	"strings"
)

type EnvironmentKeys struct {
	Connections []Connection `json:"-"`
}

// LoadEnvironmentKeys builds the desired startup configuration from trusted server variables.
func LoadEnvironmentKeys(lookup func(string) (string, bool)) (EnvironmentKeys, error) {
	var config EnvironmentKeys
	for _, spec := range []struct{ provider, name, key, endpoint string }{
		{"openai", "OpenAI Platform", "MOBIUS_SERVER_OPENAI_API_KEY", ""},
		{"anthropic", "Anthropic", "MOBIUS_SERVER_ANTHROPIC_API_KEY", ""},
		{"gemini", "Google Gemini", "MOBIUS_SERVER_GEMINI_API_KEY", ""},
		{"openrouter", "OpenRouter", "MOBIUS_SERVER_OPENROUTER_API_KEY", ""},
		{ProviderOllama, "Ollama", "MOBIUS_SERVER_OLLAMA_API_KEY", "MOBIUS_SERVER_OLLAMA_BASE_URL"},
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
	return config, nil
}

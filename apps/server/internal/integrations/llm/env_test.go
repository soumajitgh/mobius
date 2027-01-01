package llm_test

import (
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

func TestLoadEnvironmentKeys(t *testing.T) {
	env := map[string]string{
		"MOBIUS_SERVER_OPENAI_API_KEY":     " key ",
		"MOBIUS_SERVER_ANTHROPIC_API_KEY":  "key",
		"MOBIUS_SERVER_GEMINI_API_KEY":     "key",
		"MOBIUS_SERVER_OPENROUTER_API_KEY": "key",
		"MOBIUS_SERVER_OLLAMA_API_KEY":     "key",
		"MOBIUS_SERVER_OLLAMA_BASE_URL":    "https://ollama.example.org",
	}
	// Retired variables can remain in existing deployments.
	env["OPENAI_COMPATIBLE_API_KEY"] = "old-key"
	env["OPENAI_COMPATIBLE_BASE_URL"] = "https://gateway.example.org/v1"
	lookup := func(name string) (string, bool) { v, ok := env[name]; return v, ok }
	got, err := llm.LoadEnvironmentKeys(lookup)
	if err != nil || len(got.Connections) != 5 {
		t.Fatalf("invalid environment configuration: %v", err)
	}
	for _, c := range got.Connections {
		if c.Metadata.ID != "env-"+c.Metadata.Provider || c.APIKey != "key" || !llm.ValidConnection(c) {
			t.Fatal("invalid configured connection")
		}
	}
	env["MOBIUS_SERVER_OLLAMA_BASE_URL"] = "https://user:private@example.org"
	if _, err := llm.LoadEnvironmentKeys(lookup); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("expected base URL error without credentials")
	}
}

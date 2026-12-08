package builder

import (
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/llm"
)

func TestBuilderConfigKeepsProviderKeyOutOfConfig(t *testing.T) {
	r := llm.ResolvedProfile{Profile: llm.Profile{Model: "my-model"}, Connection: llm.Connection{APIKey: "test-key-never-in-config", Metadata: llm.ConnectionMetadata{AuthType: llm.AuthAPIKey, Provider: "gemini"}}}
	config, provider, err := Config(r)
	if err != nil || provider != "google" || strings.Contains(string(config), r.Connection.APIKey) {
		t.Fatal("invalid provider or credential in configuration")
	}
	r.Connection.Metadata.AuthType = llm.AuthOAuth
	if _, _, err := Config(r); err == nil {
		t.Fatal("accepted an unverified OAuth profile")
	}
}

func TestReportChecksStayInCheckout(t *testing.T) {
	for _, s := range []string{`{"directory":"../secrets","args":["git"]}`, `{"directory":"/tmp","args":["go"]}`, `{"args":[]}`, `{"args":["../program"]}`} {
		if _, err := ParseReport(`{"status":"prepared","summary":"done","checks":[` + s + `]}`); err == nil {
			t.Fatalf("invalid check accepted: %s", s)
		}
	}
}

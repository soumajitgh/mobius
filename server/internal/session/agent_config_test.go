package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/llm"
)

func TestAgentConfigKeepsProviderKeyOutOfConfig(t *testing.T) {
	r := llm.ResolvedProfile{Profile: llm.Profile{Model: "my-model"}, Connection: llm.Connection{APIKey: "test-key-never-in-config", Metadata: llm.ConnectionMetadata{AuthType: llm.AuthAPIKey, Provider: "gemini"}}}
	config, provider, err := AgentConfig(r, agent)
	if err != nil || provider != "google" || strings.Contains(string(config), r.Connection.APIKey) {
		t.Fatal("invalid provider or credential in configuration")
	}
	r.Connection.Metadata.AuthType = llm.AuthOAuth
	if _, _, err := AgentConfig(r, agent); err == nil {
		t.Fatal("accepted an unverified OAuth profile")
	}
}

func TestAgentAskRulesFollowAllowRules(t *testing.T) {
	r := llm.ResolvedProfile{Profile: llm.Profile{Model: "my-model"}, Connection: llm.Connection{APIKey: "k", Metadata: llm.ConnectionMetadata{AuthType: llm.AuthAPIKey, Provider: "gemini"}}}
	config, _, err := AgentConfig(r, Agent{Name: "a", Allow: []string{"shell", "read"}, Ask: []string{"shell"}})
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Agents map[string]struct {
			Permissions []map[string]string `json:"permissions"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(config, &parsed); err != nil {
		t.Fatal(err)
	}
	// OpenCode applies the last matching rule, so the ask rule must follow
	// the allow rule for the same action.
	rules := parsed.Agents["a"].Permissions
	last := rules[len(rules)-1]
	if len(rules) != 4 || last["action"] != "shell" || last["effect"] != "ask" {
		t.Fatalf("rules = %v", rules)
	}
}

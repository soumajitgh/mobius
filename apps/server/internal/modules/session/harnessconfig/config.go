// Package harnessconfig builds the OpenCode configuration of a session and holds
// the Mobius system prompt.
package harnessconfig

import (
	_ "embed"
	"encoding/json"
	"errors"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
)

//go:embed prompts/system.md
var systemPrompt string

// agent is the OpenCode agent sessions run as, see OpenCode. Tools outside the list are
// denied, including directories outside the session's workspace.
var agent = Agent{
	Name: "mobius", Description: "Mobius session", System: systemPrompt, Steps: 100,
	Allow: []string{"shell", "read", "glob", "grep", "edit"},
}

func Default() Agent       { return agent }
func SystemPrompt() string { return systemPrompt }

// Agent describes the primary OpenCode agent a configuration defines.
type Agent struct {
	Name, Description, System string
	Steps                     int
	// Allow lists the permitted tool actions; everything else is denied.
	Allow []string
	// Ask lists allowed actions the harness asks about before running.
	Ask []string
}

// Config returns an OpenCode configuration for the profile's provider
// and model with one primary agent, and the provider ID OpenCode uses. The
// key is read from MOBIUS_MODEL_KEY in the harness environment.
func Config(r llm.ResolvedProfile, agent Agent) ([]byte, string, error) {
	c, p := r.Connection, r.Profile
	provider := c.Metadata.Provider
	if c.Metadata.AuthType == llm.AuthOAuth {
		return nil, "", errors.New("OAuth profiles are unsupported for sandbox sessions")
	}
	spec := map[string]any{"env": []string{"MOBIUS_MODEL_KEY"}}
	body := map[string]any{}
	if p.Thinking != "" {
		switch provider {
		case "openai", "openrouter":
			body["reasoning"] = map[string]string{"effort": p.Thinking}
		case "anthropic":
			body["thinking"] = map[string]string{"type": "adaptive"}
			body["output_config"] = map[string]string{"effort": p.Thinking}
		case llm.ProviderOpenAICompatible:
			body["reasoning_effort"] = p.Thinking
		}
	}
	if p.Temperature != nil && provider != "gemini" {
		body["temperature"] = *p.Temperature
	}
	if provider == "gemini" {
		options := map[string]any{}
		if budget, ok := p.GeminiThinkingBudget(); ok {
			options["thinkingConfig"] = map[string]int32{"thinkingBudget": budget}
		} else if p.Thinking != "" {
			options["thinkingConfig"] = map[string]string{"thinkingLevel": strings.ToUpper(p.Thinking)}
		}
		if p.Temperature != nil {
			options["temperature"] = *p.Temperature
		}
		if p.MaxOutputTokens > 0 {
			options["maxOutputTokens"] = p.MaxOutputTokens
		}
		if len(options) > 0 {
			body["generationConfig"] = options
		}
	}
	if p.MaxOutputTokens > 0 && provider != "gemini" {
		switch provider {
		case "openai":
			body["max_output_tokens"] = p.MaxOutputTokens
		default:
			body["max_tokens"] = p.MaxOutputTokens
		}
	}
	switch provider {
	case "gemini":
		provider = "google"
	case "openai", "anthropic", "openrouter":
	case llm.ProviderOpenAICompatible, llm.ProviderOllama:
		endpoint := c.BaseURL
		if provider == llm.ProviderOllama {
			if endpoint == "" {
				return nil, "", errors.New("Ollama requires a base URL reachable from the sandbox")
			}
			endpoint = strings.TrimSuffix(strings.TrimRight(endpoint, "/"), "/v1") + "/v1"
		}
		spec["package"] = "@opencode/ai/providers/openai-compatible"
		spec["name"] = "Mobius"
		if c.Metadata.AuthType == llm.AuthNone {
			spec["env"] = []string{}
			spec["settings"] = map[string]string{"baseURL": endpoint, "apiKey": "ollama"}
		}
		if c.Metadata.AuthType != llm.AuthNone {
			spec["settings"] = map[string]string{"baseURL": endpoint}
		}
	default:
		return nil, "", errors.New("unsupported OpenCode provider")
	}
	spec["models"] = map[string]any{p.Model: map[string]any{"name": p.Model, "body": body}}
	permissions := []map[string]string{{"action": "*", "resource": "*", "effect": "deny"}}
	for _, action := range agent.Allow {
		permissions = append(permissions, map[string]string{"action": action, "resource": "*", "effect": "allow"})
	}
	for _, action := range agent.Ask {
		permissions = append(permissions, map[string]string{"action": action, "resource": "*", "effect": "ask"})
	}
	data, err := json.Marshal(map[string]any{"providers": map[string]any{provider: spec}, "agents": map[string]any{agent.Name: map[string]any{"description": agent.Description, "mode": "primary", "system": agent.System, "steps": agent.Steps, "permissions": permissions}}})
	return data, provider, err
}

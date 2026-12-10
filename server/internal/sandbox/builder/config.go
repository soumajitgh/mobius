package builder

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"

	"github.com/soumajitgh/mobius/server/internal/llm"
)

//go:embed prompts/system.md
var system string

//go:embed prompts/setup.md
var Setup string

//go:embed prompts/repair.md
var Repair string

// Agent describes the primary OpenCode agent a configuration defines.
type Agent struct {
	Name, Description, System string
	Steps                     int
	// Allow lists the permitted tool actions; everything else is denied.
	Allow []string
	// Ask lists allowed actions the harness asks about before running.
	Ask []string
}

// Config is mounted read-only. The API key is passed only to the OpenCode child.
func Config(r llm.ResolvedProfile) ([]byte, string, error) {
	return AgentConfig(r, Agent{
		Name: "mobius-builder", Description: "Prepare repository development tools", System: system, Steps: 40,
		Allow: []string{"shell", "read", "glob", "grep", "edit", "external_directory"},
	})
}

// AgentConfig returns an OpenCode configuration for the profile's provider
// and model with one primary agent, and the provider ID OpenCode uses. The
// key is read from MOBIUS_MODEL_KEY in the harness environment.
func AgentConfig(r llm.ResolvedProfile, agent Agent) ([]byte, string, error) {
	c, p := r.Connection, r.Profile
	provider := c.Metadata.Provider
	if c.Metadata.AuthType == llm.AuthOAuth {
		return nil, "", errors.New("OAuth profiles are unsupported for sandbox builds")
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

type Check struct {
	Directory string
	Args      []string
	Contains  string
}

type Report struct {
	Checks          []Check
	Status, Summary string
	Tools           []string
}

func ParseReport(raw string) (Report, error) {
	var r Report
	err := json.Unmarshal([]byte(raw), &r)
	if err != nil || (r.Status != "prepared" && r.Status != "blocked") || r.Summary == "" || len(r.Tools)+len(r.Checks) > 24 {
		return r, errors.New("builder returned an invalid handoff")
	}
	for _, c := range r.Checks {
		if (c.Directory != "" && !fs.ValidPath(c.Directory)) || len(c.Args) == 0 || len(c.Args) > 32 || !validExecutable(c.Args[0]) || len(c.Contains) > 200 {
			return r, errors.New("builder proposed an invalid project check")
		}
		for _, arg := range c.Args {
			if strings.ContainsRune(arg, 0) || len(arg) > 512 {
				return r, errors.New("builder proposed an invalid argument")
			}
		}
	}
	for _, name := range r.Tools {
		if !validExecutable(name) {
			return r, errors.New("builder proposed an invalid tool name")
		}
	}
	return r, nil
}

func validExecutable(name string) bool {
	return len(name) > 0 && len(name) <= 64 && name[0] != '-' && strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_+.-") == "" && name != "." && name != ".."
}

package llm

import "github.com/soumajitgh/mobius/server/internal/nanoid"

type ConnectionSaveResult struct {
	ConnectionMetadata
	CreatedProfiles int
}

type starterRole struct {
	name       string
	candidates []string
}

var starterRoles = map[string][]starterRole{
	"openai": {
		{"Balanced", []string{"gpt-5.4-mini", "gpt-5-mini", "gpt-4.1-mini"}},
		{"Fast", []string{"gpt-5.4-nano", "gpt-5-nano", "gpt-4.1-nano"}},
		{"Quality", []string{"gpt-5.5", "gpt-5.4", "gpt-5", "gpt-4.1"}},
	},
	"anthropic": {
		{"Balanced", []string{"claude-sonnet-5-5", "claude-sonnet-4-6", "claude-sonnet-4-5-20250929"}},
		{"Fast", []string{"claude-haiku-5-5", "claude-haiku-4-5-20251001"}},
		{"Quality", []string{"claude-opus-5-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6"}},
	},
	"gemini": {
		{"Balanced", []string{"gemini-3.8-flash", "gemini-3.6-flash", "gemini-3.5-flash", "gemini-2.5-flash"}},
		{"Fast", []string{"gemini-3.5-flash-lite", "gemini-3.1-flash-lite", "gemini-2.5-flash-lite"}},
		{"Quality", []string{"gemini-4-hydrogen", "gemini-2.5-pro"}},
	},
}

func starterProfiles(c ConnectionMetadata, models []string) []Profile {
	available := make(map[string]bool, len(models))
	for _, id := range models {
		available[id] = true
	}
	var profiles []Profile
	for _, role := range starterRoles[c.Provider] {
		for _, id := range role.candidates {
			if available[id] {
				profiles = append(profiles, Profile{ID: nanoid.New(), Name: role.name, Model: id, ConnectionID: c.ID})
				delete(available, id)
				break
			}
		}
	}
	return profiles
}

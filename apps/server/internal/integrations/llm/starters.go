package llm

import (
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
)

type ConnectionSaveResult struct {
	ConnectionMetadata
	CreatedProfiles int
}

const maxFallbackStarters = 3

var chatGPTModels = []string{"gpt-5.4", "gpt-5.5"}

type starterRole struct {
	candidates []string
}

var starterRoles = map[string][]starterRole{
	"openai": {
		{[]string{"gpt-5.4-mini", "gpt-5-mini", "gpt-4.1-mini"}},
		{[]string{"gpt-5.4-nano", "gpt-5-nano", "gpt-4.1-nano"}},
		{[]string{"gpt-5.5", "gpt-5.4", "gpt-5", "gpt-4.1"}},
	},
	"anthropic": {
		{[]string{"claude-sonnet-5-5", "claude-sonnet-4-6", "claude-sonnet-4-5-20250929", "claude-sonnet-4-5"}},
		{[]string{"claude-haiku-5-5", "claude-haiku-4-5-20251001", "claude-haiku-4-5"}},
		{[]string{"claude-opus-5-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-opus-4-5"}},
	},
	"gemini": {
		{[]string{"gemini-3.8-flash", "gemini-3.6-flash", "gemini-3.5-flash", "gemini-2.5-flash"}},
		{[]string{"gemini-3.5-flash-lite", "gemini-3.1-flash-lite", "gemini-2.5-flash-lite"}},
		{[]string{"gemini-4-hydrogen", "gemini-2.5-pro"}},
	},
	"openrouter": {
		{[]string{"anthropic/claude-sonnet-4.6", "anthropic/claude-sonnet-4.5", "anthropic/claude-sonnet-4", "openai/gpt-5.4-mini", "openai/gpt-5-mini", "openai/gpt-4.1-mini"}},
		{[]string{"google/gemini-2.5-flash", "openai/gpt-5.4-nano", "openai/gpt-5-nano", "anthropic/claude-haiku-4.5"}},
		{[]string{"anthropic/claude-opus-4.6", "openai/gpt-5.4", "openai/gpt-5", "google/gemini-2.5-pro"}},
	},
	ProviderClaude: {
		{[]string{"claude-sonnet-5-5"}},
		{[]string{"claude-haiku-4-5"}},
		{[]string{"claude-opus-5-5"}},
	},
	ProviderAntigravity: {
		{[]string{"gemini-4-neon"}},
		{[]string{"gemini-3.8-flash"}},
		{[]string{"gemini-4-hydrogen"}},
	},
	ProviderChatGPT: {
		{[]string{"gpt-5.4"}},
		{[]string{"gpt-5.5"}},
	},
}

// StarterProfiles selects ready-to-use profiles named after their model ID from
// the provider's validated model list.
func StarterProfiles(c ConnectionMetadata, models []string) []Profile {
	if c.Provider == ProviderChatGPT && len(models) == 0 && !c.NeedsSignIn {
		models = chatGPTModels
	}
	available := make(map[string]bool, len(models))
	for _, id := range models {
		if ValidModelID(id) {
			available[id] = true
		}
	}
	var profiles []Profile
	for _, role := range starterRoles[c.Provider] {
		for _, id := range role.candidates {
			if available[id] {
				profiles = append(profiles, Profile{ID: nanoid.New(), Name: id, Model: id, ConnectionID: c.ID})
				delete(available, id)
				break
			}
		}
	}
	if len(profiles) > 0 || len(available) == 0 {
		return profiles
	}
	return fallbackStarterProfiles(c.ID, models)
}

func fallbackStarterProfiles(connectionID string, models []string) []Profile {
	pick := func(allowNonChat bool) []Profile {
		seen := make(map[string]bool, len(models))
		var out []Profile
		for _, id := range models {
			if !ValidModelID(id) || seen[id] {
				continue
			}
			if !allowNonChat && isNonChatModel(id) {
				continue
			}
			seen[id] = true
			out = append(out, Profile{ID: nanoid.New(), Name: id, Model: id, ConnectionID: connectionID})
			if len(out) == maxFallbackStarters {
				break
			}
		}
		return out
	}
	if out := pick(false); len(out) > 0 {
		return out
	}
	return pick(true)
}

func isNonChatModel(id string) bool {
	lower := strings.ToLower(id)
	for _, token := range []string{
		"embed", "tts", "whisper", "dall-e", "moderation",
		"image", "audio", "realtime", "transcribe", "sora",
		"babbage", "davinci", "veo", "imagen", "aqa",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

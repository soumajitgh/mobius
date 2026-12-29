package llm

import "strings"

// ThinkingLevels lists explicit overrides supported by this model family.
// The empty value always delegates reasoning configuration to the provider.
func ThinkingLevels(provider, model string) []string {
	if provider == "openrouter" {
		family, id, ok := strings.Cut(model, "/")
		if !ok {
			return nil
		}
		if family == "google" {
			family = "gemini"
		}
		return ThinkingLevels(family, id)
	}
	switch provider {
	case ProviderAntigravity:
		switch model {
		case "gemini-4-neon", "gemini-4-hydrogen":
			return []string{"low", "medium", "high", "xhigh"}
		case "gemini-4-carbon", "gemini-4-argon", "gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash":
			return []string{"low", "medium", "high"}
		case "gemini-3.1-pro":
			return []string{"low", "high"}
		}
	case "openai", ProviderChatGPT, ProviderOpenAICompatible:
		if strings.Contains(model, "chat") || strings.Contains(model, "-pro") {
			return nil
		}
		if strings.HasPrefix(model, "gpt-5.2") || strings.HasPrefix(model, "gpt-5.4") || strings.HasPrefix(model, "gpt-5.5") {
			return []string{"low", "medium", "high", "xhigh"}
		}
		if strings.HasPrefix(model, "gpt-5") || strings.HasPrefix(model, "o3") || strings.HasPrefix(model, "o4-mini") {
			return []string{"low", "medium", "high"}
		}
	case "anthropic", ProviderClaude:
		if strings.HasPrefix(model, "claude-sonnet-4-6") || strings.HasPrefix(model, "claude-opus-4-6") || strings.HasPrefix(model, "claude-opus-4-7") || strings.HasPrefix(model, "claude-opus-4-8") || strings.HasPrefix(model, "claude-opus-5") || strings.HasPrefix(model, "claude-sonnet-5") {
			return []string{"low", "medium", "high"}
		}
	case "gemini":
		if strings.HasPrefix(model, "gemini-2.5-flash") || model == "gemini-2.5-pro" {
			return []string{"low", "medium", "high"}
		}
		if strings.HasPrefix(model, "gemini-3") && strings.Contains(model, "flash") && !strings.Contains(model, "image") && !strings.Contains(model, "tts") {
			return []string{"low", "medium", "high"}
		}
		if strings.HasPrefix(model, "gemini-3") && strings.Contains(model, "pro") && !strings.Contains(model, "image") {
			return []string{"low", "high"}
		}
	}
	return nil
}

// Gemini 2.5 accepts a token budget for thinking. Later families accept a level.
func (p Profile) GeminiThinkingBudget() (int32, bool) {
	if !strings.HasPrefix(p.Model, "gemini-2.5-") {
		return 0, false
	}
	switch p.Thinking {
	case "low":
		return 512, true
	case "medium":
		return 2048, true
	case "high":
		return 8192, true
	}
	return 0, false
}

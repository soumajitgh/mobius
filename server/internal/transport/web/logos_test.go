package web

import "testing"

func TestModelLogo(t *testing.T) {
	for _, c := range []struct{ provider, model, want string }{
		{"openai", "gpt-5.2", "OpenAI"},
		{"chatgpt", "gpt-5.5-codex", "OpenAI"},
		{"openai", "o4-mini", "OpenAI"},
		{"anthropic", "claude-sonnet-4-6", "Anthropic"},
		{"gemini", "gemini-2.5-pro", "Google"},
		{"openrouter", "anthropic/claude-opus-4-7", "Anthropic"},
		{"openrouter", "google/gemini-3-flash", "Google"},
		{"openrouter", "meta-llama/llama-4-maverick", "Meta"},
		{"openrouter", "x-ai/grok-4", "xAI"},
		{"openrouter", "deepseek/deepseek-v3.2", "DeepSeek"},
		{"openrouter", "somelab/qwen3-coder", "Qwen"},
		{"ollama", "mistral-small", "Mistral AI"},
		{"openai-compatible", "my-model", ""},
	} {
		if got := modelLogo(c.provider, c.model); got.Name != c.want {
			t.Errorf("modelLogo(%q, %q) = %q, want %q", c.provider, c.model, got.Name, c.want)
		}
	}
	for key, l := range labLogos {
		if _, err := logos.ReadFile("assets/logos/" + l.Src); err != nil {
			t.Errorf("logo %s: %v", key, err)
		}
	}
}

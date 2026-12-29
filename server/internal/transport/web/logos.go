package web

import (
	"strings"

	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm/providers"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
)

// labLogos maps a logo key to its file under /web/assets/logos and the lab it
// stands for. Mono logos are drawn in black and inverted by the stylesheet.
var labLogos = map[string]settingsview.Logo{
	"openai":      {Src: "openai.svg", Name: "OpenAI", Mono: true},
	"anthropic":   {Src: "anthropic.svg", Name: "Anthropic", Mono: true},
	"claude":      {Src: "claude-color.svg", Name: "Anthropic"},
	"gemini":      {Src: "gemini-color.svg", Name: "Google"},
	"antigravity": {Src: "antigravity-color.svg", Name: "Google"},
	"openrouter":  {Src: "openrouter.svg", Name: "OpenRouter", Mono: true},
	"meta":        {Src: "meta-color.svg", Name: "Meta"},
	"mistral":     {Src: "mistral-color.svg", Name: "Mistral AI"},
	"deepseek":    {Src: "deepseek-color.svg", Name: "DeepSeek"},
	"qwen":        {Src: "qwen-color.svg", Name: "Qwen"},
	"grok":        {Src: "grok.svg", Name: "xAI", Mono: true},
	"kimi":        {Src: "kimi.svg", Name: "Moonshot AI", Mono: true},
	"zhipu":       {Src: "zhipu-color.svg", Name: "Z.ai"},
	"cohere":      {Src: "cohere-color.svg", Name: "Cohere"},
	"nvidia":      {Src: "nvidia-color.svg", Name: "NVIDIA"},
	"perplexity":  {Src: "perplexity-color.svg", Name: "Perplexity"},
	"minimax":     {Src: "minimax-color.svg", Name: "MiniMax"},
	"ollama":      {Src: "ollama.svg", Name: "Ollama", Mono: true},
}

func logo(key string) settingsview.Logo {
	l, ok := labLogos[key]
	if !ok {
		return settingsview.Logo{}
	}
	l.Src = "/web/assets/logos/" + l.Src
	return l
}

// providerLogo is the logo of the service a connection signs in to.
func providerLogo(provider string) settingsview.Logo {
	switch provider {
	case llm.ProviderChatGPT, providers.OpenAI:
		return logo("openai")
	case llm.ProviderClaude:
		return logo("claude")
	case llm.ProviderAntigravity:
		return logo("antigravity")
	case providers.Anthropic:
		return logo("anthropic")
	case providers.Gemini:
		return logo("gemini")
	case providers.OpenRouter:
		return logo("openrouter")
	case llm.ProviderOllama:
		return logo("ollama")
	}
	return settingsview.Logo{}
}

// openRouterLabs maps OpenRouter's model ID prefixes to logos.
var openRouterLabs = map[string]string{
	"openai": "openai", "anthropic": "claude", "google": "gemini", "meta-llama": "meta",
	"mistralai": "mistral", "deepseek": "deepseek", "qwen": "qwen", "x-ai": "grok",
	"moonshotai": "kimi", "z-ai": "zhipu", "thudm": "zhipu", "cohere": "cohere",
	"nvidia": "nvidia", "perplexity": "perplexity", "minimax": "minimax",
}

// modelPrefixes recognizes a lab from a bare model ID.
var modelPrefixes = []struct{ prefix, logo string }{
	{"gpt-", "openai"}, {"chatgpt", "openai"}, {"codex", "openai"}, {"o1", "openai"}, {"o3", "openai"}, {"o4", "openai"},
	{"claude", "claude"}, {"gemini", "gemini"}, {"gemma", "gemini"}, {"llama", "meta"},
	{"mistral", "mistral"}, {"mixtral", "mistral"}, {"codestral", "mistral"}, {"devstral", "mistral"}, {"magistral", "mistral"},
	{"deepseek", "deepseek"}, {"qwen", "qwen"}, {"qwq", "qwen"}, {"grok", "grok"}, {"kimi", "kimi"},
	{"glm", "zhipu"}, {"command", "cohere"}, {"minimax", "minimax"},
}

// modelLogo is the logo of the lab that made a model. Models it does not
// recognize take their connection's logo; a blank logo draws a generic icon.
func modelLogo(provider, model string) settingsview.Logo {
	id := strings.ToLower(model)
	if lab, rest, ok := strings.Cut(id, "/"); ok {
		if key, known := openRouterLabs[lab]; known {
			return logo(key)
		}
		id = rest
	}
	for _, p := range modelPrefixes {
		if strings.HasPrefix(id, p.prefix) {
			return logo(p.logo)
		}
	}
	switch provider {
	case llm.ProviderChatGPT, providers.OpenAI:
		return logo("openai")
	case providers.Anthropic:
		return logo("claude")
	case providers.Gemini:
		return logo("gemini")
	}
	return settingsview.Logo{}
}

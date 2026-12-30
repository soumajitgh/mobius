package eino

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/cloudwego/eino-ext/components/model/ollama"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

func (f *Factory) newOllama(ctx context.Context, p llm.Profile, c llm.Connection) (*ollama.ChatModel, error) {
	baseURL := c.BaseURL
	if baseURL == "" {
		baseURL = "http://127.0.0.1:11434"
	}
	cfg := &ollama.ChatModelConfig{
		BaseURL: baseURL, HTTPClient: f.client, Model: p.Model,
		Options: &ollama.Options{},
	}
	cfg.Options.NumPredict = p.MaxOutputTokens
	if p.Temperature != nil {
		cfg.Options.Temperature = float32(*p.Temperature)
	}
	explicitZero := p.Temperature != nil && cfg.Options.Temperature == 0
	if c.APIKey != "" || explicitZero {
		client := *f.client
		client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			req = req.Clone(req.Context())
			if c.APIKey != "" {
				req.Header.Set("Authorization", "Bearer "+c.APIKey)
			}
			// Ollama's Eino component omits zero-valued options on the wire.
			if explicitZero {
				if err := setOllamaZeroTemperature(req); err != nil {
					return nil, err
				}
			}
			return f.transport().RoundTrip(req)
		})
		cfg.HTTPClient = &client
	}
	return ollama.NewChatModel(ctx, cfg)
}

func setOllamaZeroTemperature(req *http.Request) error {
	var body map[string]json.RawMessage
	if err := readRequestJSON(req, &body); err != nil {
		return err
	}
	options := make(map[string]json.RawMessage)
	if raw := body["options"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &options); err != nil {
			return err
		}
	}
	if _, exists := options["temperature"]; !exists {
		options["temperature"] = json.RawMessage("0")
	}
	raw, err := json.Marshal(options)
	if err != nil {
		return err
	}
	body["options"] = raw
	return setRequestJSON(req, body)
}

package runner

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/secretstore"
)

func TestEmitterRedactsSecrets(t *testing.T) {
	var buf bytes.Buffer
	out := &emitter{enc: json.NewEncoder(&buf)}
	out.setRedactor(secretstore.NewRedactor("sk-model-secret-1111", "ghp_token_secret_2222"))

	out.emit(protocol.Event{
		Type:  protocol.EventToolCall,
		Error: "auth failed with sk-model-secret-1111",
		Text:  "pushed using ghp_token_secret_2222",
		Tool: &protocol.ToolCall{
			Title:     "git push ghp_token_secret_2222",
			Locations: []string{"/tmp/ghp_token_secret_2222"},
			Content: []protocol.ToolContent{
				{Type: "terminal", Text: "GITHUB_TOKEN=ghp_token_secret_2222"},
				{Type: "diff", Path: "a.txt", OldText: "sk-model-secret-1111", NewText: "ghp_token_secret_2222"},
			},
		},
		Plan: []protocol.PlanEntry{
			{Content: "use ghp_token_secret_2222"},
		},
	})

	raw := buf.String()
	if strings.Contains(raw, "sk-model-secret-1111") || strings.Contains(raw, "ghp_token_secret_2222") {
		t.Fatalf("emitted event leaked secret:\n%s", raw)
	}
	if !strings.Contains(raw, secretstore.Redacted) {
		t.Fatalf("expected %s marker in output:\n%s", secretstore.Redacted, raw)
	}
}

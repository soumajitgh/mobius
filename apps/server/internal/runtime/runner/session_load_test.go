package runner

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

func TestOpenHarnessSessionKeepsConversation(t *testing.T) {
	agentIn, clientOut := io.Pipe()
	clientIn, agentOut := io.Pipe()
	defer clientOut.Close()
	defer agentOut.Close()
	var sent string
	acp.NewConnection(func(_ context.Context, method string, params json.RawMessage) (any, *acp.RequestError) {
		if method == acp.AgentMethodSessionNew {
			sent = string(params)
			return map[string]any{"sessionId": "new"}, nil
		}
		return nil, acp.NewInternalError(map[string]any{"error": "unknown format"})
	}, agentOut, agentIn)
	conn := acp.NewConnection(harnessHooks{}.handler(), clientOut, clientIn)
	paths := sessionPaths{Workspace: "/workspace", State: t.TempDir()}
	meta := map[string]any{"agent": "x"}
	saved := func() string {
		data, _ := os.ReadFile(paths.harnessID())
		return string(data)
	}
	if err := os.WriteFile(paths.harnessID(), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := openHarnessSession(t.Context(), conn, paths, []any{}, nil, true); err == nil || !strings.Contains(err.Error(), "load the conversation") || saved() != "old" {
		t.Errorf("error = %v with conversation %q saved", err, saved())
	}
	if id, resumed, err := openHarnessSession(t.Context(), conn, paths, []any{}, meta, false); err != nil || id != "new" || resumed || saved() != "new" {
		t.Errorf("session = %q, %v, %v with conversation %q saved", id, resumed, err, saved())
	}
	if !strings.Contains(sent, `"_meta":{"agent":"x"}`) {
		t.Errorf("session/new parameters = %s", sent)
	}
	// A session without a conversation starts one either way.
	if err := os.Remove(paths.harnessID()); err != nil {
		t.Fatal(err)
	}
	if id, _, err := openHarnessSession(t.Context(), conn, paths, []any{}, nil, true); err != nil || id != "new" {
		t.Errorf("first session = %q, %v", id, err)
	}
}

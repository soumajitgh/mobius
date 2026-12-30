package runner

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

func translate(t *testing.T, updates ...string) []protocol.Event {
	t.Helper()
	var out bytes.Buffer
	tr := newTranslator(&emitter{enc: json.NewEncoder(&out)})
	for _, u := range updates {
		tr.update(json.RawMessage(`{"sessionId":"ses_1","update":` + u + `}`))
	}
	var events []protocol.Event
	dec := json.NewDecoder(&out)
	for dec.More() {
		var e protocol.Event
		if err := dec.Decode(&e); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	return events
}

func TestTranslatorChunks(t *testing.T) {
	events := translate(t,
		`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Hm"}}`,
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"A"}}`,
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"B"}}`,
		`{"sessionUpdate":"agent_message_chunk","messageId":"m2","content":{"type":"text","text":"C"}}`,
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"image","data":"x"}}`,
		`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"echo"}}`,
		`{"sessionUpdate":"plan","entries":[{"content":"Step","status":"pending","priority":"high"}]}`,
		`{"sessionUpdate":"agent_message_chunk","messageId":"m2","content":{"type":"text","text":"D"}}`,
		`{"sessionUpdate":"available_commands_update","availableCommands":[]}`,
	)
	want := []struct {
		typ        protocol.EventType
		item, text string
	}{
		{protocol.EventChunk, "thought-1", "Hm"},
		{protocol.EventChunk, "message-2", "A"},
		{protocol.EventChunk, "message-2", "B"},
		{protocol.EventChunk, "message-3", "C"},
		{protocol.EventPlan, "plan", ""},
		{protocol.EventChunk, "message-4", "D"},
	}
	if len(events) != len(want) {
		t.Fatalf("events = %+v", events)
	}
	for i, w := range want {
		if events[i].Type != w.typ || events[i].Item != w.item || events[i].Text != w.text {
			t.Fatalf("event %d = %+v, want %+v", i, events[i], w)
		}
	}
	if events[1].Kind != protocol.ChunkMessage || events[0].Kind != protocol.ChunkThought {
		t.Fatalf("kinds = %q, %q", events[0].Kind, events[1].Kind)
	}
	if p := events[4].Plan; len(p) != 1 || p[0].Content != "Step" || p[0].Priority != "high" {
		t.Fatalf("plan = %+v", p)
	}
}

func TestTranslatorMergesToolUpdates(t *testing.T) {
	events := translate(t,
		`{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Edit main.go","kind":"edit","status":"pending","locations":[{"path":"/w/main.go"}]}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed","content":[{"type":"diff","path":"/w/main.go","oldText":"a","newText":"b"},{"type":"diff","path":"/w/new.go","oldText":null,"newText":"c"},{"type":"content","content":{"type":"text","text":"ok"}}]}`,
		`{"sessionUpdate":"tool_call","toolCallId":"c2","title":"go test","kind":"execute","status":"completed","rawOutput":{"output":"PASS"}}`,
		`{"sessionUpdate":"tool_call_update","status":"failed"}`,
	)
	if len(events) != 3 {
		t.Fatalf("events = %+v", events)
	}
	first, second, third := events[0].Tool, events[1].Tool, events[2].Tool
	if events[0].Item != "tool-c1" || first.Status != "pending" || first.Locations[0] != "/w/main.go" || len(first.Content) != 0 {
		t.Fatalf("first = %+v", events[0])
	}
	if second.Title != "Edit main.go" || second.Kind != "edit" || second.Status != "completed" || len(second.Content) != 3 {
		t.Fatalf("second = %+v", second)
	}
	if d := second.Content[1]; d.Type != "diff" || d.OldText != "" || d.NewText != "c" {
		t.Fatalf("new-file diff = %+v", d)
	}
	if third.Content[0].Type != "terminal" || third.Content[0].Text != "PASS" {
		t.Fatalf("raw output = %+v", third)
	}
}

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

func TestParseAvailableCommandsUpdate(t *testing.T) {
	raw := json.RawMessage(`{"sessionId":"ses_1","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"/compact","description":"Summarize history"},{"name":"review","description":"Review changes","input":{"hint":"branch or path"}},{"name":"compact","description":"duplicate"},{"name":"   ","description":"empty"}]}}`)
	cmds, ok := parseAvailableCommandsUpdate(raw)
	if !ok {
		t.Fatal("expected available_commands_update to parse")
	}
	if len(cmds) != 2 {
		t.Fatalf("len(cmds) = %d, want 2: %+v", len(cmds), cmds)
	}
	if cmds[0].Name != "compact" || cmds[0].Description != "Summarize history" || cmds[0].InputHint != "" {
		t.Fatalf("cmds[0] = %+v", cmds[0])
	}
	if cmds[1].Name != "review" || cmds[1].InputHint != "branch or path" {
		t.Fatalf("cmds[1] = %+v", cmds[1])
	}
	if _, ok := parseAvailableCommandsUpdate(json.RawMessage(`{"update":{"sessionUpdate":"plan"}}`)); ok {
		t.Fatal("expected non-command update to return false")
	}
}

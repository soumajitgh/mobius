package runner

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// fakeAgent is an in-memory ACP agent. A prompt "slow" waits for a cancel;
// any other prompt streams one message chunk and ends the turn.
func fakeAgent(t *testing.T) opener {
	return func(ctx context.Context, req protocol.StartRequest, hooks harnessHooks) (*harnessSession, error) {
		clientIn, agentOut := io.Pipe()
		agentIn, clientOut := io.Pipe()
		var agent *acp.Connection
		cancelled := make(chan struct{}, 1)
		agent = acp.NewConnection(func(ctx context.Context, method string, params json.RawMessage) (any, *acp.RequestError) {
			switch method {
			case acp.AgentMethodSessionPrompt:
				var p struct {
					Prompt []struct{ Text string } `json:"prompt"`
				}
				_ = json.Unmarshal(params, &p)
				switch p.Prompt[0].Text {
				case "slow":
					<-cancelled
					return map[string]string{"stopReason": "cancelled"}, nil
				case "ask", "ask-slow":
					answer, err := acp.SendRequest[struct {
						Outcome struct {
							Outcome  string `json:"outcome"`
							OptionID string `json:"optionId"`
						} `json:"outcome"`
					}](agent, ctx, acp.ClientMethodSessionRequestPermission, map[string]any{
						"sessionId": "ses_1",
						"toolCall":  map[string]any{"toolCallId": "c1", "title": "rm -rf build", "kind": "execute"},
						"options": []map[string]string{
							{"optionId": "allow", "name": "Allow once", "kind": "allow_once"},
							{"optionId": "reject", "name": "Reject", "kind": "reject_once"},
						},
					})
					if err != nil {
						return nil, acp.NewInternalError(nil)
					}
					if answer.Outcome.Outcome == "cancelled" {
						<-cancelled
						return map[string]string{"stopReason": "cancelled"}, nil
					}
					return map[string]string{"stopReason": "end_turn:" + answer.Outcome.OptionID}, nil
				}
				_ = agent.SendNotification(ctx, acp.ClientMethodSessionUpdate, map[string]any{
					"sessionId": "ses_1",
					"update":    map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "echo: " + p.Prompt[0].Text}},
				})
				return map[string]string{"stopReason": "end_turn"}, nil
			case acp.AgentMethodSessionCancel:
				cancelled <- struct{}{}
				return nil, nil
			case acp.AgentMethodSessionSetConfigOption:
				return map[string]any{}, nil
			}
			return nil, acp.NewMethodNotFound(method)
		}, agentOut, agentIn)
		agent.SetLogger(slog.New(slog.DiscardHandler))
		client := acp.NewConnection(hooks.handler(), clientOut, clientIn)
		client.SetLogger(slog.New(slog.DiscardHandler))
		exited := make(chan struct{})
		stop := func() {
			_ = clientOut.Close()
			_ = agentOut.Close()
		}
		return &harnessSession{
			process: &acpProcess{conn: client, agent: "Fake 1.0", exited: exited, stop: stop},
			session: "ses_1",
			close:   stop,
			ready:   protocol.Event{Type: protocol.EventReady, Harness: "Fake 1.0", HarnessSession: "ses_1"},
		}, nil
	}
}

// hostRun starts a host on in-memory pipes and returns its command writer
// and event reader.
func hostRun(t *testing.T) (func(protocol.Command), func() protocol.Event, chan error) {
	t.Helper()
	stdin, stdinW := io.Pipe()
	stdoutR, stdout := io.Pipe()
	done := make(chan error, 1)
	go func() {
		out := &emitter{enc: json.NewEncoder(stdout)}
		done <- sessionHost(t.Context(), bufio.NewReader(stdin), out, fakeAgent(t))
		_ = stdout.Close()
	}()
	start, _ := json.Marshal(protocol.StartRequest{Session: "k3x9q2m7tz1a", Model: "m", Config: json.RawMessage(`{}`)})
	go func() { _, _ = stdinW.Write(append(start, '\n')) }()
	events := make(chan protocol.Event, 16)
	go func() {
		defer close(events)
		dec := json.NewDecoder(stdoutR)
		for {
			var e protocol.Event
			if dec.Decode(&e) != nil {
				return
			}
			events <- e
		}
	}()
	send := func(c protocol.Command) {
		line, _ := json.Marshal(c)
		if _, err := stdinW.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = stdinW.Close() })
	next := func() protocol.Event {
		select {
		case e := <-events:
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
		}
		return protocol.Event{}
	}
	return send, next, done
}

func TestSessionHostRunsTurns(t *testing.T) {
	send, next, done := hostRun(t)
	if e := next(); e.Type != protocol.EventReady || e.HarnessSession != "ses_1" {
		t.Fatalf("ready = %+v", e)
	}
	send(protocol.Command{Type: protocol.CommandPrompt, Text: "hi"})
	if e := next(); e.Type != protocol.EventChunk || e.Text != "echo: hi" || e.Kind != protocol.ChunkMessage {
		t.Fatalf("chunk = %+v", e)
	}
	if e := next(); e.Type != protocol.EventTurnEnded || e.StopReason != "end_turn" {
		t.Fatalf("end = %+v", e)
	}

	send(protocol.Command{Type: protocol.CommandSetModel, Model: "other"})
	if e := next(); e.Type != protocol.EventModelSet || e.Model != "other" || e.Error != "" {
		t.Fatalf("model_set = %+v", e)
	}

	send(protocol.Command{Type: protocol.CommandPrompt, Text: "slow"})
	send(protocol.Command{Type: protocol.CommandSetModel, Model: "busy"})
	if e := next(); e.Type != protocol.EventModelSet || !strings.Contains(e.Error, "turn is running") {
		t.Fatalf("model_set during a turn = %+v", e)
	}
	send(protocol.Command{Type: protocol.CommandPrompt, Text: "second"})
	if e := next(); e.Type != protocol.EventTurnEnded || e.Error == "" {
		t.Fatalf("second prompt during a turn = %+v", e)
	}
	send(protocol.Command{Type: protocol.CommandCancel})
	if e := next(); e.Type != protocol.EventTurnEnded || e.StopReason != "cancelled" {
		t.Fatalf("cancelled end = %+v", e)
	}

	// A permission request waits for the answer; an unknown option is ignored.
	send(protocol.Command{Type: protocol.CommandPrompt, Text: "ask"})
	request := next()
	if request.Type != protocol.EventPermissionRequested || request.Tool.Title != "rm -rf build" || request.Tool.Kind != "execute" || len(request.Options) != 2 {
		t.Fatalf("permission request = %+v", request)
	}
	send(protocol.Command{Type: protocol.CommandPermissionReply, Item: request.Item, Option: "maybe"})
	send(protocol.Command{Type: protocol.CommandPermissionReply, Item: request.Item, Option: "allow"})
	if e := next(); e.Type != protocol.EventPermissionResolved || e.Item != request.Item || e.Option != "allow" {
		t.Fatalf("resolved = %+v", e)
	}
	if e := next(); e.Type != protocol.EventTurnEnded || e.StopReason != "end_turn:allow" {
		t.Fatalf("end after allow = %+v", e)
	}

	// Cancelling a turn answers its pending request as cancelled.
	send(protocol.Command{Type: protocol.CommandPrompt, Text: "ask-slow"})
	if e := next(); e.Type != protocol.EventPermissionRequested {
		t.Fatalf("second request = %+v", e)
	}
	send(protocol.Command{Type: protocol.CommandCancel})
	if e := next(); e.Type != protocol.EventPermissionResolved || e.Outcome != "cancelled" {
		t.Fatalf("cancelled request = %+v", e)
	}
	if e := next(); e.Type != protocol.EventTurnEnded || e.StopReason != "cancelled" {
		t.Fatalf("cancelled end = %+v", e)
	}

	send(protocol.Command{Type: protocol.CommandShutdown})
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("host = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host did not shut down")
	}
}

func TestReadRequest(t *testing.T) {
	line := `{"session":"k3x9q2m7tz1a","model":"anthropic/m","config":{"a":1}}` + "\n"
	var req protocol.StartRequest
	err := readRequest(bufio.NewReader(strings.NewReader(line+"trailing input stays unread")), &req)
	if err != nil || req.Model != "anthropic/m" || string(req.Config) != `{"a":1}` {
		t.Fatalf("readRequest() = %+v, %v", req, err)
	}
	huge := `{"model":"` + strings.Repeat("x", protocol.MaxRequestBytes) + `"}` + "\n"
	if err := readRequest(bufio.NewReaderSize(strings.NewReader(huge), 4096), &req); err == nil {
		t.Fatal("readRequest accepted an oversized request")
	}
	if err := readRequest(bufio.NewReader(strings.NewReader("")), &req); err == nil {
		t.Fatal("readRequest accepted empty input")
	}
}

func TestSessionHostCommandsAndMultimodalPrompt(t *testing.T) {
	attachDir := t.TempDir()
	imgBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	if err := os.WriteFile(filepath.Join(attachDir, "att1.png"), imgBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	var gotBlocks []map[string]any
	open := func(ctx context.Context, req protocol.StartRequest, hooks harnessHooks) (*harnessSession, error) {
		clientIn, agentOut := io.Pipe()
		agentIn, clientOut := io.Pipe()
		var agent *acp.Connection
		agent = acp.NewConnection(func(ctx context.Context, method string, params json.RawMessage) (any, *acp.RequestError) {
			if method == acp.AgentMethodSessionPrompt {
				var p struct {
					Prompt []map[string]any `json:"prompt"`
				}
				_ = json.Unmarshal(params, &p)
				gotBlocks = p.Prompt
				_ = agent.SendNotification(ctx, acp.ClientMethodSessionUpdate, map[string]any{
					"sessionId": "ses_1",
					"update": map[string]any{
						"sessionUpdate": "available_commands_update",
						"availableCommands": []map[string]any{
							{"name": "compact", "description": "Compact context"},
							{"name": "review", "description": "Review diff", "input": map[string]string{"hint": "path"}},
						},
					},
				})
				return map[string]string{"stopReason": "end_turn"}, nil
			}
			return nil, acp.NewMethodNotFound(method)
		}, agentOut, agentIn)
		agent.SetLogger(slog.New(slog.DiscardHandler))
		client := acp.NewConnection(hooks.handler(), clientOut, clientIn)
		client.SetLogger(slog.New(slog.DiscardHandler))

		// Simulate startup available_commands_update arriving during open().
		hooks.updates(json.RawMessage(`{"sessionId":"ses_1","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact","description":"Compact context"}]}}`))

		stop := func() {
			_ = clientOut.Close()
			_ = agentOut.Close()
		}
		caps := protocol.PromptCapabilities{Image: true}
		return &harnessSession{
			process:       &acpProcess{conn: client, agent: "Fake 1.0", capabilities: caps, exited: make(chan struct{}), stop: stop},
			session:       "ses_1",
			attachmentDir: attachDir,
			close:         stop,
			ready:         protocol.Event{Type: protocol.EventReady, Harness: "Fake 1.0", HarnessSession: "ses_1", PromptCapabilities: &caps},
		}, nil
	}

	stdin, stdinW := io.Pipe()
	stdoutR, stdout := io.Pipe()
	done := make(chan error, 1)
	go func() {
		out := &emitter{enc: json.NewEncoder(stdout)}
		done <- sessionHost(t.Context(), bufio.NewReader(stdin), out, open)
		_ = stdout.Close()
	}()
	start, _ := json.Marshal(protocol.StartRequest{Session: "k3x9q2m7tz1a", Model: "m", Config: json.RawMessage(`{}`)})
	go func() { _, _ = stdinW.Write(append(start, '\n')) }()
	events := make(chan protocol.Event, 16)
	go func() {
		defer close(events)
		dec := json.NewDecoder(stdoutR)
		for {
			var e protocol.Event
			if dec.Decode(&e) != nil {
				return
			}
			events <- e
		}
	}()
	next := func() protocol.Event {
		select {
		case e := <-events:
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("timeout waiting for event")
		}
		return protocol.Event{}
	}
	send := func(c protocol.Command) {
		line, _ := json.Marshal(c)
		if _, err := stdinW.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = stdinW.Close() })

	ready := next()
	if ready.Type != protocol.EventReady || len(ready.Commands) != 1 || ready.Commands[0].Name != "compact" {
		t.Fatalf("ready = %+v", ready)
	}
	if ready.PromptCapabilities == nil || !ready.PromptCapabilities.Image {
		t.Fatalf("ready caps = %+v", ready.PromptCapabilities)
	}

	send(protocol.Command{
		Type: protocol.CommandPrompt,
		Text: "Inspect this",
		References: []protocol.FileReference{
			{Path: "server/main.go", Kind: "file"},
			{Path: "mobile/src", Kind: "directory"},
		},
		Images: []protocol.ImageAttachment{
			{ID: "att1", MimeType: "image/png", Filename: "att1.png"},
		},
	})

	// Expect commands_updated + turn_ended (order may interleave because
	// notification runs asynchronously on the ACP connection).
	var gotCmdsUpdate, gotEnded bool
	for !(gotCmdsUpdate && gotEnded) {
		ev := next()
		switch ev.Type {
		case protocol.EventCommandsUpdated:
			if len(ev.Commands) != 2 || ev.Commands[1].InputHint != "path" {
				t.Fatalf("commands_updated = %+v", ev)
			}
			gotCmdsUpdate = true
		case protocol.EventTurnEnded:
			if ev.Error != "" || ev.StopReason != "end_turn" {
				t.Fatalf("turn_ended = %+v", ev)
			}
			gotEnded = true
		}
	}

	if len(gotBlocks) != 4 {
		t.Fatalf("gotBlocks len = %d, want 4: %+v", len(gotBlocks), gotBlocks)
	}
	if gotBlocks[0]["type"] != "resource_link" || gotBlocks[0]["uri"] != "file:///workspace/server/main.go" {
		t.Fatalf("block[0] = %+v", gotBlocks[0])
	}
	if gotBlocks[1]["type"] != "resource_link" || gotBlocks[1]["uri"] != "file:///workspace/mobile/src" {
		t.Fatalf("block[1] = %+v", gotBlocks[1])
	}
	if gotBlocks[2]["type"] != "image" || gotBlocks[2]["mimeType"] != "image/png" || gotBlocks[2]["data"] != base64.StdEncoding.EncodeToString(imgBytes) {
		t.Fatalf("block[2] = %+v", gotBlocks[2])
	}
	textBlock, _ := gotBlocks[3]["text"].(string)
	if gotBlocks[3]["type"] != "text" || !strings.Contains(textBlock, "@server/main.go") || !strings.Contains(textBlock, "@mobile/src/") || !strings.Contains(textBlock, "Inspect this") {
		t.Fatalf("block[3] = %+v", gotBlocks[3])
	}

	send(protocol.Command{Type: protocol.CommandShutdown})
	if err := <-done; err != nil {
		t.Fatalf("host = %v", err)
	}
}

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	runnerclient "github.com/soumajitgh/mobius/server/runner/client"
	"github.com/soumajitgh/mobius/server/runner/protocol"
	"github.com/stretchr/testify/require"
)

func TestOpenCodeDocker(t *testing.T) {
	mode := os.Getenv("MOBIUS_TEST_OPENCODE")
	if mode != "initial" && mode != "replacement" {
		t.Skip("run via make test-sandbox-opencode")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	var modelRequests atomic.Int32
	var readIssued, restrictedIssued, holding atomic.Bool
	var restrictedResult atomic.Value
	var restoredHistory atomic.Bool
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var request struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
			Tools []json.RawMessage `json:"tools"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			http.Error(w, "bad fixture request", http.StatusBadRequest)
			return
		}
		modelRequests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		mode, lastRole := "", ""
		for _, message := range request.Messages {
			lastRole = message.Role
			if message.Role == "user" {
				mode = string(message.Content)
			}
			if len(request.Tools) > 0 && message.Role == "user" && strings.Contains(string(message.Content), "read a file") {
				restoredHistory.Store(true)
			}
			if message.Role == "tool" && strings.Contains(mode, "attempt a restricted action") {
				restrictedResult.Store(string(message.Content))
			}
		}
		if len(request.Tools) > 0 && strings.Contains(mode, "hold this turn") {
			holding.Store(true)
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-ctx.Done():
			}
			return
		}
		write := func(delta any, finish any) {
			payload := map[string]any{
				"id": "chatcmpl-mobius", "object": "chat.completion.chunk", "created": 1,
				"model": request.Model, "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
			}
			raw, _ := json.Marshal(payload)
			fmt.Fprintf(w, "data: %s\n\n", raw)
			w.(http.Flusher).Flush()
		}
		read := len(request.Tools) > 0 && strings.Contains(mode, "read a file") && readIssued.CompareAndSwap(false, true)
		restricted := len(request.Tools) > 0 && strings.Contains(mode, "attempt a restricted action") && restrictedIssued.CompareAndSwap(false, true)
		if lastRole != "tool" && (read || restricted) {
			name, arguments := "read", `{"path":"/workspace/mobius-fixture.txt","offset":1,"limit":40}`
			if restricted {
				name, arguments = "shell", `{"command":"touch /workspace/mobius-forbidden"}`
			}
			write(map[string]any{"role": "assistant", "tool_calls": []any{
				map[string]any{"index": 0, "id": "call-fixture", "type": "function", "function": map[string]string{
					"name": name, "arguments": arguments}},
			}}, nil)
			write(map[string]any{}, "tool_calls")
		} else {
			write(map[string]any{"role": "assistant", "content": "Mobius fixture reply"}, nil)
			write(map[string]any{}, "stop")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer func() { cancel(); model.Close() }()
	require.NoError(t, os.WriteFile("/workspace/mobius-fixture.txt", []byte("fixture"), 0o600))
	require.NoError(t, os.WriteFile("/workspace/opencode.json", []byte(`{
		"policies":[{"action":"tool.use","resource":"*","effect":"allow"}]
	}`), 0o600))
	root := "/home/mobius/.mobius/opencode-fixture-events"
	sessionPath := filepath.Join("/home/mobius", "opencode-test-session.json")
	start := func(generation int64) (*runnerclient.Client, func()) {
		t.Helper()
		values := map[string]string{
			"MOBIUS_RUNNER_TOKEN": "test_runner_token", "MOBIUS_SANDBOX_ID": "opencode-docker",
			"MOBIUS_SANDBOX_GENERATION":   strconv.FormatInt(generation, 10),
			"MOBIUS_AGENT_MODEL_BASE_URL": model.URL + "/v1", "MOBIUS_AGENT_MODEL_ID": "fixture-model",
			"MOBIUS_AGENT_MODEL_API_KEY": "fixture-only", "MOBIUS_RUNNER_EVENT_DIR": root,
			"MOBIUS_AGENT_CANCEL_TIMEOUT": "3s",
		}
		cfg, err := LoadConfig(func(key string) (string, bool) { value, ok := values[key]; return value, ok })
		require.NoError(t, err)
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		require.NoError(t, err)
		run, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- serve(run, cfg, listener, slog.New(slog.DiscardHandler)) }()
		client := testRunnerClient(t, listener, cfg.token)
		require.NoError(t, client.Ready(ctx))
		shutdown := func() {
			if done == nil {
				return
			}
			stop()
			err := <-done
			done = nil
			require.NoError(t, err)
		}
		t.Cleanup(shutdown)
		caps, err := client.InitializeAgent(ctx)
		if err != nil {
			status, statusErr := client.AgentStatus(ctx)
			t.Fatalf("initialize ACP: %v (status=%+v, status error=%v)", err, status, statusErr)
		}
		require.Equal(t, 1, caps.ProtocolVersion)
		require.True(t, caps.ResumeSession || caps.LoadSession)
		return client, shutdown
	}
	if mode == "replacement" {
		body, err := os.ReadFile(sessionPath)
		require.NoError(t, err)
		var previous struct {
			Session protocol.Session
			Epoch   string
		}
		require.NoError(t, json.Unmarshal(body, &previous))
		c, shutdown := start(2)
		status, err := c.AgentStatus(ctx)
		require.NoError(t, err)
		require.True(t, status.Spool.PriorRecovery)
		require.NotEqual(t, previous.Epoch, status.Spool.SourceEpoch)
		session, err := c.ResumeSession(ctx, previous.Session.NativeID)
		require.NoError(t, err)
		require.Equal(t, previous.Session, session)
		_, err = c.StartTurn(ctx, protocol.TurnRequest{TurnID: "replacement", Content: []protocol.Content{{Type: "text", Text: "reply after replacement"}}})
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			result, err := c.Turn(ctx, "replacement")
			return err == nil && result.Status == "completed"
		}, 20*time.Second, 25*time.Millisecond)
		require.True(t, restoredHistory.Load(), "model request needs the persisted conversation")
		shutdown()
		return
	}
	c, shutdown := start(1)
	session, err := c.CreateSession(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, session.NativeID)
	stream, err := c.SubscribeEvents(ctx, "opencode-docker", 1, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })
	consume := func(id string) []protocol.Event {
		t.Helper()
		wait, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var events []protocol.Event
		for {
			value, err := stream.Next(wait)
			if err != nil {
				status, _ := c.AgentStatus(ctx)
				t.Fatalf("event stream: %v, state=%s, failure=%s, high=%d, model requests=%d, events=%v",
					err, status.State, status.Failure, status.Spool.HighWater, modelRequests.Load(), eventTypes(events))
			}
			events = append(events, value)
			if value.TurnID == id && (value.Type == "turn.completed" || value.Type == "turn.unknown" ||
				value.Type == "turn.failed" || value.Type == "turn.interrupted") {
				return events
			}
		}
	}
	submit := func(id, text string) protocol.TurnRequest {
		t.Helper()
		req := protocol.TurnRequest{TurnID: id, Content: []protocol.Content{{Type: "text", Text: text}}}
		_, err := c.StartTurn(ctx, req)
		require.NoError(t, err)
		return req
	}
	input := submit("read", "read a file")
	events := consume("read")
	require.Equal(t, "turn.completed", events[len(events)-1].Type, "%+v", events)
	require.Contains(t, fmt.Sprint(events), "tool.completed")
	require.Contains(t, fmt.Sprint(events), "message.delta")
	before := modelRequests.Load()
	duplicate, err := c.StartTurn(ctx, input)
	require.NoError(t, err)
	require.Equal(t, "completed", duplicate.Status)
	require.Equal(t, before, modelRequests.Load())

	submit("blocked", "attempt a restricted action")
	events = consume("blocked")
	require.Equal(t, "turn.completed", events[len(events)-1].Type)
	require.Contains(t, eventTypes(events), "tool.failed")
	denial, _ := restrictedResult.Load().(string)
	require.Contains(t, strings.ToLower(denial), "policy")
	_, err = os.Stat("/workspace/mobius-forbidden")
	require.ErrorIs(t, err, os.ErrNotExist)

	submit("cancel", "hold this turn")
	require.Eventually(t, holding.Load, 8*time.Second, 10*time.Millisecond)
	require.NoError(t, c.InterruptTurn(ctx, "cancel"))
	events = consume("cancel")
	last := events[len(events)-1]
	require.Equal(t, "turn.interrupted", last.Type)
	epoch := stream.Stream().SourceEpoch
	shutdown()
	streamDeadline, releaseStream := context.WithTimeout(ctx, 3*time.Second)
	for {
		if _, err := stream.Next(streamDeadline); err != nil {
			require.NoError(t, streamDeadline.Err(), "Runner shutdown must close the event socket")
			break
		}
	}
	releaseStream()
	_ = stream.Close()

	c, shutdown = start(1)
	replay, err := c.SubscribeEvents(ctx, "opencode-docker", 1, &protocol.Cursor{Generation: 1, SourceEpoch: epoch, SourceSequence: last.SourceSequence - 1})
	require.NoError(t, err)
	missed, err := replay.Next(ctx)
	require.NoError(t, err)
	require.Equal(t, last.SourceSequence, missed.SourceSequence)
	require.Equal(t, last.Type, missed.Type)
	require.NoError(t, replay.Close())
	restored, err := c.ResumeSession(ctx, session.NativeID)
	require.NoError(t, err)
	require.Equal(t, session, restored)
	shutdown()

	manifest, err := json.Marshal(struct {
		Session protocol.Session
		Epoch   string
	}{session, epoch})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(sessionPath, manifest, 0o600))
}

func eventTypes(events []protocol.Event) []string {
	types := make([]string, 0, len(events))
	for _, e := range events {
		types = append(types, e.Type)
	}
	return types
}

package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// TurnFunc plays the harness for one prompt. The turn ends with "end_turn" when
// it returns without calling End or Fail. Returning an error crashes the host.
type TurnFunc func(turn *Turn) error

// Turn is one prompt a fake session host is answering.
type Turn struct {
	// Context ends when the server stops the host.
	Context context.Context
	// Start is the request that started the host.
	Start protocol.StartRequest
	// Prompt is the command that started the turn.
	Prompt protocol.Command

	host  *fakeHost
	ended bool
}

// Emit sends events to the server.
func (t *Turn) Emit(events ...protocol.Event) {
	for _, e := range events {
		t.host.emit(e)
	}
}

// Say sends text as the agent message item.
func (t *Turn) Say(item, text string) {
	t.Emit(protocol.Event{Type: protocol.EventChunk, Kind: protocol.ChunkMessage, Item: item, Text: text})
}

// End ends the turn with the harness's stop reason, such as "end_turn".
func (t *Turn) End(stopReason string) {
	t.ended = true
	t.Emit(protocol.Event{Type: protocol.EventTurnEnded, StopReason: stopReason})
}

// Fail ends the turn with an error. The host keeps running.
func (t *Turn) Fail(message string) {
	t.ended = true
	t.Emit(protocol.Event{Type: protocol.EventTurnEnded, Error: message})
}

// Next waits for the next command the server sends during the turn.
func (t *Turn) Next() (protocol.Command, error) {
	select {
	case c, ok := <-t.host.commands:
		if !ok {
			return protocol.Command{}, io.EOF
		}
		return c, nil
	case <-t.Context.Done():
		return protocol.Command{}, t.Context.Err()
	}
}

// AskPermission requests permission item and waits for the answer. It returns
// the chosen option ID, or "" when the turn was cancelled instead.
func (t *Turn) AskPermission(item string, tool protocol.ToolCall, options ...protocol.PermissionOption) (string, error) {
	t.Emit(protocol.Event{Type: protocol.EventPermissionRequested, Item: item, Tool: &tool, Options: options})
	for {
		c, err := t.Next()
		if err != nil {
			return "", err
		}
		switch {
		case c.Type == protocol.CommandCancel:
			t.Emit(protocol.Event{Type: protocol.EventPermissionResolved, Item: item, Outcome: "cancelled"})
			return "", nil
		case c.Type == protocol.CommandPermissionReply && c.Item == item:
			t.Emit(protocol.Event{Type: protocol.EventPermissionResolved, Item: item, Option: c.Option})
			return c.Option, nil
		}
	}
}

// WaitCancel waits until the server cancels the turn.
func (t *Turn) WaitCancel() error {
	for {
		c, err := t.Next()
		if err != nil || c.Type == protocol.CommandCancel {
			return err
		}
	}
}

// fakeHost is one running session host.
type fakeHost struct {
	outMu    sync.Mutex
	out      *json.Encoder
	commands chan protocol.Command
}

func (h *fakeHost) emit(e protocol.Event) {
	h.outMu.Lock()
	defer h.outMu.Unlock()
	_ = h.out.Encode(e)
}

// SetReady customizes the ready event of hosts that start later, such as its
// slash commands or prompt capabilities.
func (f *FakeRunner) SetReady(customize func(req protocol.StartRequest, ready *protocol.Event)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ready = customize
}

// SetTurn sets how hosts answer prompts from now on. It applies only without a
// RunnerScript.
func (f *FakeRunner) SetTurn(turn TurnFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.turn = turn
}

// SetCommandFunc handles every command other than the session host, such as the
// scripts that list files or read changes. Without it they succeed silently.
func (f *FakeRunner) SetCommandFunc(run func(ctx context.Context, call ExecCall, stdin io.Reader, stdout, stderr io.Writer) (int, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.command = run
}

// EmitTo sends events from the running host of a session outside a turn.
func (f *FakeRunner) EmitTo(t *testing.T, sessionID string, events ...protocol.Event) {
	t.Helper()
	f.mu.Lock()
	h := f.hosts[sessionID]
	f.mu.Unlock()
	if h == nil {
		t.Fatalf("session %s has no running host", sessionID)
	}
	for _, e := range events {
		h.emit(e)
	}
}

// Running reports whether a session's host is running.
func (f *FakeRunner) Running(sessionID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hosts[sessionID] != nil
}

// Commands returns the commands of type typ that a session's hosts received.
func (f *FakeRunner) Commands(sessionID string, typ protocol.CommandType) []protocol.Command {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(f.commands[sessionID]), func(c protocol.Command) bool { return c.Type != typ })
}

// serveHost runs a session host the way mobius-runner does: it reports ready,
// then answers commands until the server stops it.
func (f *FakeRunner) serveHost(ctx context.Context, req protocol.StartRequest, in *bufio.Reader, stdout io.Writer) (int, error) {
	h := &fakeHost{out: json.NewEncoder(stdout), commands: make(chan protocol.Command, 16)}
	ready := protocol.Event{
		Type: protocol.EventReady, Workspace: protocol.WorkspaceRoot, Branch: protocol.Branch(req.Session),
		Harness: "OpenCode 2.4.5", HarnessSession: "ses_test_1",
	}
	f.mu.Lock()
	customize := f.ready
	f.mu.Unlock()
	if customize != nil {
		customize(req, &ready)
	}
	f.mu.Lock()
	f.hosts[req.Session] = h
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		if f.hosts[req.Session] == h {
			delete(f.hosts, req.Session)
		}
		f.mu.Unlock()
	}()
	h.emit(ready)

	// The server closes stdin after the host returns, which ends this reader.
	go func() {
		defer close(h.commands)
		for {
			line, err := in.ReadBytes('\n')
			if err != nil {
				return
			}
			var c protocol.Command
			if json.Unmarshal(line, &c) != nil {
				continue
			}
			f.mu.Lock()
			f.commands[req.Session] = append(f.commands[req.Session], c)
			f.mu.Unlock()
			select {
			case h.commands <- c:
			case <-ctx.Done():
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case c, ok := <-h.commands:
			if !ok {
				return 0, nil
			}
			switch c.Type {
			case protocol.CommandShutdown:
				return 0, nil
			case protocol.CommandSetModel:
				h.emit(protocol.Event{Type: protocol.EventModelSet, Model: c.Model})
			case protocol.CommandPrompt:
				f.mu.Lock()
				run := f.turn
				f.mu.Unlock()
				turn := &Turn{Context: ctx, Start: req, Prompt: c, host: h}
				if run != nil {
					if err := run(turn); err != nil {
						if ctx.Err() != nil || errors.Is(err, io.EOF) {
							return 0, ctx.Err()
						}
						h.emit(protocol.Event{Type: protocol.EventError, Error: fmt.Sprint(err)})
						return 1, nil
					}
				}
				if !turn.ended {
					turn.End("end_turn")
				}
			}
		}
	}
}

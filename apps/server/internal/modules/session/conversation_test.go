package session_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// hostRuntime plays a session host: it reads the start request, reports
// ready, then answers commands until stdin closes. Each prompt runs the
// test's turn script, which writes the turn's events; it can read later
// commands, such as a cancel, from cmds, and returns true to make the host
// fail.
type hostRuntime struct {
	turn func(prompt protocol.Command, cmds <-chan protocol.Command, out *json.Encoder) (crash bool)

	mu       sync.Mutex
	starts   []protocol.StartRequest
	commands []protocol.Command
	deleted  []string
}

func (f *hostRuntime) EnsureSessionRunning(_ context.Context, _, _ string) error { return nil }
func (f *hostRuntime) StopSession(_ context.Context, _, _ string) error          { return nil }
func (f *hostRuntime) RemoveSession(_ context.Context, _, sessionID string) error {
	f.mu.Lock()
	f.deleted = append(f.deleted, sessionID)
	f.mu.Unlock()
	return nil
}

func (f *hostRuntime) ExecSession(ctx context.Context, _, _ string, argv []string, stdin io.Reader, stdout, _ io.Writer) (int, error) {
	in := bufio.NewReader(stdin)
	line, err := in.ReadBytes('\n')
	if err != nil {
		return 1, nil
	}
	var req protocol.StartRequest
	_ = json.Unmarshal(line, &req)
	f.mu.Lock()
	f.starts = append(f.starts, req)
	harnessSession := "ses_" + string(rune('0'+len(f.starts)))
	f.mu.Unlock()
	out := json.NewEncoder(stdout)
	_ = out.Encode(protocol.Event{Type: protocol.EventReady, Harness: "OpenCode 2.4.5", HarnessSession: harnessSession})

	cmds := make(chan protocol.Command)
	go func() {
		defer close(cmds)
		for {
			line, err := in.ReadBytes('\n')
			if err != nil {
				return
			}
			var c protocol.Command
			if json.Unmarshal(line, &c) == nil {
				f.mu.Lock()
				f.commands = append(f.commands, c)
				f.mu.Unlock()
				cmds <- c
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case c, open := <-cmds:
			if !open || c.Type == protocol.CommandShutdown {
				return 0, nil
			}
			switch c.Type {
			case protocol.CommandPrompt:
				if f.turn(c, cmds, out) {
					_ = out.Encode(protocol.Event{Type: protocol.EventError, Error: "the harness exited"})
					return 1, nil
				}
			case protocol.CommandSetModel:
				_ = out.Encode(protocol.Event{Type: protocol.EventModelSet, Model: c.Model})
			}
		}
	}
}

func (f *hostRuntime) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.starts)
}

func (f *hostRuntime) sent(typ protocol.CommandType) []protocol.Command {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []protocol.Command
	for _, c := range f.commands {
		if c.Type == typ {
			out = append(out, c)
		}
	}
	return out
}

// endTurn is a turn that only ends.
func endTurn(_ protocol.Command, _ <-chan protocol.Command, out *json.Encoder) bool {
	_ = out.Encode(protocol.Event{Type: protocol.EventTurnEnded, StopReason: "end_turn"})
	return false
}

func readyHostSession(t *testing.T, rt session.Runtime, opts ...func(*session.Options)) (*session.Manager, *session.Session) {
	t.Helper()
	m, _, projectID := setupWith(t, rt, opts...)
	s := create(t, m, projectID)
	if got := settled(t, m, s.ID); got.Status != session.Ready {
		t.Fatalf("session status = %s (%s)", got.Status, got.LastError)
	}
	return m, s
}

// idle waits for the session's turn to end and returns its transcript.
func idle(t *testing.T, m *session.Manager, id string) session.Transcript {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tr, err := m.Transcript(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !tr.Running {
			return tr
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("turn did not end")
	return session.Transcript{}
}

func types(events []session.Event) []session.EventType {
	var out []session.EventType
	for _, e := range events {
		out = append(out, e.Type)
	}
	return out
}

func sameTypes(got, want []session.EventType) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func next(t *testing.T, events <-chan session.Event) session.Event {
	t.Helper()
	select {
	case e := <-events:
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	return session.Event{}
}

func TestSendRecordsTurnOnOneHost(t *testing.T) {
	rt := &hostRuntime{turn: func(prompt protocol.Command, _ <-chan protocol.Command, out *json.Encoder) bool {
		if prompt.Text == "again" {
			return endTurn(prompt, nil, out)
		}
		_ = out.Encode(protocol.Event{Type: protocol.EventChunk, Item: "thought-1", Kind: protocol.ChunkThought, Text: "Looking "})
		_ = out.Encode(protocol.Event{Type: protocol.EventChunk, Item: "thought-1", Kind: protocol.ChunkThought, Text: "around."})
		_ = out.Encode(protocol.Event{Type: protocol.EventToolCall, Item: "tool-1", Tool: &protocol.ToolCall{Title: "ls", Kind: "execute", Status: "pending"}})
		_ = out.Encode(protocol.Event{Type: protocol.EventToolCall, Item: "tool-1", Tool: &protocol.ToolCall{Title: "ls", Kind: "execute", Status: "in_progress"}})
		_ = out.Encode(protocol.Event{Type: protocol.EventToolCall, Item: "tool-1", Tool: &protocol.ToolCall{
			Title: "ls", Kind: "execute", Status: "completed", Content: []protocol.ToolContent{{Type: "terminal", Text: "README.md"}},
		}})
		_ = out.Encode(protocol.Event{Type: protocol.EventPlan, Item: "plan", Plan: []protocol.PlanEntry{{Content: "Read", Status: "completed"}}})
		_ = out.Encode(protocol.Event{Type: protocol.EventChunk, Item: "message-2", Kind: protocol.ChunkMessage, Text: "Hello, "})
		_ = out.Encode(protocol.Event{Type: protocol.EventChunk, Item: "message-2", Kind: protocol.ChunkMessage, Text: "world."})
		_ = out.Encode(protocol.Event{Type: protocol.EventTurnEnded, StopReason: "end_turn"})
		return false
	}}
	m, s := readyHostSession(t, rt)
	if err := m.Send(t.Context(), s.ID, "  hi there \n"); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	// The tool call's progress between its first and final state is not stored.
	want := []session.EventType{
		session.EventUserMessage, session.EventTurnStarted, session.EventAgentThought,
		session.EventToolCall, session.EventToolCall, session.EventPlan, session.EventAgentMessage, session.EventTurnEnded,
	}
	if got := types(tr.Events); !sameTypes(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i, e := range tr.Events {
		if e.Seq != int64(i+1) || e.Delta || e.Transient {
			t.Fatalf("event %d = %+v", i, e)
		}
	}
	if tr.Events[0].Text != "hi there" || tr.Events[2].Text != "Looking around." || tr.Events[6].Text != "Hello, world." {
		t.Fatalf("texts = %q, %q, %q", tr.Events[0].Text, tr.Events[2].Text, tr.Events[6].Text)
	}
	if p := tr.Events[1].Profile; p == nil || p.ID != "profile" || p.Model != "test-model" {
		t.Fatalf("turn profile = %+v", p)
	}
	if tr.Events[3].ItemID != tr.Events[4].ItemID || tr.Events[3].Tool.Status != "pending" || tr.Events[4].Tool.Status != "completed" {
		t.Fatalf("tool events = %+v, %+v", tr.Events[3].Tool, tr.Events[4].Tool)
	}

	// The next turn reuses the running harness.
	if err := m.Send(t.Context(), s.ID, "again"); err != nil {
		t.Fatal(err)
	}
	idle(t, m, s.ID)
	if n := rt.startCount(); n != 1 {
		t.Fatalf("host starts = %d, want 1", n)
	}
	if prompts := rt.sent(protocol.CommandPrompt); len(prompts) != 2 || prompts[0].Text != "hi there" {
		t.Fatalf("prompts = %+v", prompts)
	}
	if got, _ := m.Get(t.Context(), s.ID); got.HarnessSessionID != "ses_1" || got.Harness != "OpenCode 2.4.5" {
		t.Fatalf("harness = %q %q", got.Harness, got.HarnessSessionID)
	}
}

func TestLastActivityFollowsLatestEvent(t *testing.T) {
	rt := &hostRuntime{turn: func(prompt protocol.Command, _ <-chan protocol.Command, out *json.Encoder) bool {
		return endTurn(prompt, nil, out)
	}}
	m, s := readyHostSession(t, rt)
	before, err := m.LastActivity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := before[s.ID]; ok {
		t.Fatalf("a session without events has activity %v", before[s.ID])
	}
	if err := m.Send(t.Context(), s.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	after, err := m.LastActivity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if last := tr.Events[len(tr.Events)-1].Time; !after[s.ID].Equal(last) {
		t.Fatalf("activity = %v, want the latest event's time %v", after[s.ID], last)
	}
}

func TestSubscribeReplaysThenFollows(t *testing.T) {
	release := make(chan struct{})
	rt := &hostRuntime{turn: func(_ protocol.Command, _ <-chan protocol.Command, out *json.Encoder) bool {
		_ = out.Encode(protocol.Event{Type: protocol.EventChunk, Item: "message-1", Kind: protocol.ChunkMessage, Text: "Hi"})
		_ = out.Encode(protocol.Event{Type: protocol.EventToolCall, Item: "tool-1", Tool: &protocol.ToolCall{Title: "go test", Kind: "execute", Status: "pending"}})
		_ = out.Encode(protocol.Event{Type: protocol.EventToolCall, Item: "tool-1", Tool: &protocol.ToolCall{Title: "go test", Kind: "execute", Status: "in_progress"}})
		<-release
		_ = out.Encode(protocol.Event{Type: protocol.EventToolCall, Item: "tool-1", Tool: &protocol.ToolCall{Title: "go test", Kind: "execute", Status: "completed"}})
		_ = out.Encode(protocol.Event{Type: protocol.EventTurnEnded, StopReason: "end_turn"})
		return false
	}}
	m, s := readyHostSession(t, rt)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events, err := m.Subscribe(ctx, s.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(t.Context(), s.ID, "first"); err != nil {
		t.Fatal(err)
	}
	if e := next(t, events); e.Type != session.EventUserMessage || e.Seq != 1 {
		t.Fatalf("1 = %+v", e)
	}
	if e := next(t, events); e.Type != session.EventTurnStarted || e.Seq != 2 {
		t.Fatalf("2 = %+v", e)
	}
	if e := next(t, events); !e.Delta || e.Text != "Hi" || e.Seq != 0 {
		t.Fatalf("delta = %+v", e)
	}
	if e := next(t, events); e.Type != session.EventAgentMessage || e.Text != "Hi" || e.Seq != 3 {
		t.Fatalf("stored message = %+v", e)
	}
	if e := next(t, events); e.Type != session.EventToolCall || e.Seq != 4 || e.Tool.Status != "pending" {
		t.Fatalf("tool start = %+v", e)
	}
	if e := next(t, events); !e.Transient || e.Seq != 0 || e.Tool.Status != "in_progress" {
		t.Fatalf("tool progress = %+v", e)
	}
	if err := m.Send(t.Context(), s.ID, "second"); !errors.Is(err, session.ErrBusy) {
		t.Fatalf("Send during a turn = %v, want ErrBusy", err)
	}
	if err := m.Start(t.Context(), s.ID); !errors.Is(err, session.ErrBusy) {
		t.Fatalf("Start during a turn = %v, want ErrBusy", err)
	}
	if err := m.SetProfile(t.Context(), s.ID, "fast"); !errors.Is(err, session.ErrBusy) {
		t.Fatalf("SetProfile during a turn = %v, want ErrBusy", err)
	}
	close(release)
	if e := next(t, events); e.Type != session.EventToolCall || e.Seq != 5 || e.Tool.Status != "completed" {
		t.Fatalf("tool end = %+v", e)
	}
	if e := next(t, events); e.Type != session.EventTurnEnded || e.Seq != 6 {
		t.Fatalf("end = %+v", e)
	}

	// A reconnect replays only what came after its cursor.
	replay, err := m.Subscribe(ctx, s.ID, 4)
	if err != nil {
		t.Fatal(err)
	}
	if e := next(t, replay); e.Seq != 5 {
		t.Fatalf("replayed = %+v", e)
	}
	if e := next(t, replay); e.Seq != 6 {
		t.Fatalf("replayed = %+v", e)
	}
}

func TestCancelStopsTurn(t *testing.T) {
	rt := &hostRuntime{turn: func(_ protocol.Command, cmds <-chan protocol.Command, out *json.Encoder) bool {
		_ = out.Encode(protocol.Event{Type: protocol.EventToolCall, Item: "tool-1", Tool: &protocol.ToolCall{Title: "sleep", Kind: "execute", Status: "in_progress"}})
		for c := range cmds {
			if c.Type == protocol.CommandCancel {
				_ = out.Encode(protocol.Event{Type: protocol.EventTurnEnded, StopReason: "cancelled"})
				return false
			}
		}
		return false
	}}
	m, s := readyHostSession(t, rt)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events, err := m.Subscribe(ctx, s.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(t.Context(), s.ID, "work"); err != nil {
		t.Fatal(err)
	}
	// Cancel once the harness has the turn.
	for e := next(t, events); e.Type != session.EventToolCall; e = next(t, events) {
	}
	if err := m.Cancel(t.Context(), s.ID); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	got := types(tr.Events)
	want := []session.EventType{session.EventUserMessage, session.EventTurnStarted, session.EventToolCall, session.EventToolCall, session.EventTurnEnded}
	if !sameTypes(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	// A call the cancelled turn left running is stored as failed.
	if tool := tr.Events[3].Tool; tool.Status != session.ToolFailed {
		t.Fatalf("settled tool = %+v", tool)
	}
	if end := tr.Events[4]; end.StopReason != "cancelled" {
		t.Fatalf("end = %+v", end)
	}
	if n := rt.startCount(); n != 1 {
		t.Fatalf("host starts = %d, want 1", n)
	}
}

func TestFailedTurnRecordsError(t *testing.T) {
	rt := &hostRuntime{turn: func(prompt protocol.Command, _ <-chan protocol.Command, out *json.Encoder) bool {
		if prompt.Text == "again" {
			return endTurn(prompt, nil, out)
		}
		_ = out.Encode(protocol.Event{Type: protocol.EventChunk, Item: "message-1", Kind: protocol.ChunkMessage, Text: "partial"})
		_ = out.Encode(protocol.Event{Type: protocol.EventTurnEnded, Error: "model unavailable"})
		return false
	}}
	m, s := readyHostSession(t, rt)
	if err := m.Send(t.Context(), s.ID, "go"); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	want := []session.EventType{session.EventUserMessage, session.EventTurnStarted, session.EventAgentMessage, session.EventError, session.EventTurnEnded}
	if got := types(tr.Events); !sameTypes(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if tr.Events[3].Text != "The turn failed: model unavailable" || tr.Events[4].StopReason != "error" {
		t.Fatalf("error = %+v, end = %+v", tr.Events[3], tr.Events[4])
	}
	// The harness survives a failed turn.
	if err := m.Send(t.Context(), s.ID, "again"); err != nil {
		t.Fatal(err)
	}
	idle(t, m, s.ID)
	if n := rt.startCount(); n != 1 {
		t.Fatalf("host starts = %d, want 1", n)
	}
}

func TestHarnessCrashRestartsOnNextTurn(t *testing.T) {
	rt := &hostRuntime{turn: func(prompt protocol.Command, _ <-chan protocol.Command, out *json.Encoder) bool {
		if prompt.Text == "crash" {
			return true
		}
		return endTurn(prompt, nil, out)
	}}
	m, s := readyHostSession(t, rt)
	if err := m.Send(t.Context(), s.ID, "crash"); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	last := tr.Events[len(tr.Events)-2]
	if last.Type != session.EventError || last.Text != "The harness stopped: the harness exited" {
		t.Fatalf("events = %v, error %+v", types(tr.Events), last)
	}
	if err := m.Send(t.Context(), s.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	tr = idle(t, m, s.ID)
	if end := tr.Events[len(tr.Events)-1]; end.StopReason != "end_turn" {
		t.Fatalf("end = %+v", end)
	}
	if n := rt.startCount(); n != 2 {
		t.Fatalf("host starts = %d, want 2", n)
	}
	if got, _ := m.Get(t.Context(), s.ID); got.HarnessSessionID != "ses_2" {
		t.Fatalf("harness session = %q, want the restarted one", got.HarnessSessionID)
	}
}

func TestSetProfileRestartsHarness(t *testing.T) {
	rt := &hostRuntime{turn: endTurn}
	m, s := readyHostSession(t, rt)
	if err := m.SetProfile(t.Context(), s.ID, "missing"); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("missing profile = %v", err)
	}
	if err := m.SetProfile(t.Context(), s.ID, "fast"); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Get(t.Context(), s.ID); got.ProfileID != "fast" {
		t.Fatalf("profile = %q", got.ProfileID)
	}
	if err := m.Send(t.Context(), s.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	change := tr.Events[0]
	if change.Type != session.EventProfileChanged || change.Profile.ID != "fast" || change.Profile.Model != "fast-model" {
		t.Fatalf("change = %+v", change)
	}
	if p := tr.Events[2].Profile; p.ID != "fast" {
		t.Fatalf("turn profile = %+v", p)
	}
	// OpenCode reads the model from its configuration, so the harness starts
	// again on the new profile.
	if n := rt.startCount(); n != 2 {
		t.Fatalf("host starts = %d, want 2", n)
	}
	rt.mu.Lock()
	model := rt.starts[1].Model
	rt.mu.Unlock()
	if model != "anthropic/fast-model" {
		t.Fatalf("restarted model = %q", model)
	}
	if len(rt.sent(protocol.CommandShutdown)) != 1 {
		t.Fatalf("commands = %+v", rt.commands)
	}
}

// modelHarness keeps the model out of its configuration, like harnesses that
// switch models in place.
type modelHarness struct{}

func (modelHarness) Supports(llm.ConnectionMetadata, llm.Profile) error { return nil }
func (modelHarness) Approves(session.Approval) error                    { return nil }

func (modelHarness) Launch(p llm.ResolvedProfile, opts session.LaunchOptions) (protocol.StartRequest, error) {
	config, _ := json.Marshal(map[string]string{"approval": string(opts.Approval)})
	return protocol.StartRequest{Harness: "test", Model: p.Profile.Model, Config: config, Key: p.Connection.APIKey}, nil
}

func TestSetProfileSwitchesModelInPlace(t *testing.T) {
	rt := &hostRuntime{turn: endTurn}
	m, s := readyHostSession(t, rt, func(o *session.Options) {
		o.Harnesses = map[string]session.Harness{session.HarnessOpenCode: modelHarness{}}
	})
	if err := m.SetProfile(t.Context(), s.ID, "fast"); err != nil {
		t.Fatal(err)
	}
	if err := m.Send(t.Context(), s.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	idle(t, m, s.ID)
	if n := rt.startCount(); n != 1 {
		t.Fatalf("host starts = %d, want 1", n)
	}
	if switched := rt.sent(protocol.CommandSetModel); len(switched) != 1 || switched[0].Model != "fast-model" {
		t.Fatalf("set_model = %+v", switched)
	}
}

func TestSendValidates(t *testing.T) {
	m, s := readyHostSession(t, &hostRuntime{turn: endTurn})
	if err := m.Send(t.Context(), s.ID, " \n "); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("empty message = %v", err)
	}
	if err := m.Send(t.Context(), "6f1c7a52-6a55-4d8e-9a39-1ea1d7d6f4b8", "hi"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("missing session = %v", err)
	}
}

func TestDeleteStopsHostAndRemovesTranscript(t *testing.T) {
	rt := &hostRuntime{turn: endTurn}
	m, s := readyHostSession(t, rt)
	if err := m.Send(t.Context(), s.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	idle(t, m, s.ID)
	if err := m.Delete(t.Context(), s.ID); err != nil {
		t.Fatal(err)
	}
	if len(rt.sent(protocol.CommandShutdown)) != 1 || len(rt.deleted) != 1 {
		t.Fatalf("commands = %+v, deleted = %v", rt.commands, rt.deleted)
	}
	tr, err := m.Transcript(t.Context(), s.ID)
	if err != nil || len(tr.Events) != 0 {
		t.Fatalf("transcript after delete = %+v, %v", tr, err)
	}
}

func TestNewEndsInterruptedTurns(t *testing.T) {
	rt := &hostRuntime{turn: endTurn}
	m, db, projectID := setupWith(t, rt)
	s := create(t, m, projectID)
	settled(t, m, s.ID)
	// A previous process recorded a turn's start and a question, and stopped.
	for seq, typ := range []session.EventType{session.EventUserMessage, session.EventTurnStarted, session.EventPermissionRequested} {
		data := "{}"
		if typ == session.EventPermissionRequested {
			data = `{"permission":{"options":[{"id":"allow","name":"Allow","kind":"allow_once"}]}}`
		}
		if err := db.WithContext(t.Context()).Table("session_events").Create(map[string]any{
			"session_id": s.ID,
			"seq":        seq + 1,
			"type":       string(typ),
			"item_id":    "p1",
			"data":       data,
			"created_at": time.Now().UTC().Format(time.RFC3339Nano),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	again, err := session.New(t.Context(), db, session.Options{Runtime: rt, Profiles: profiles{}})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	tr, err := again.Transcript(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := types(tr.Events)
	if len(got) != 6 || got[3] != session.EventPermissionResolved || got[4] != session.EventError || got[5] != session.EventTurnEnded || tr.Running {
		t.Fatalf("events = %v, running %v", got, tr.Running)
	}
	if p := tr.Events[3].Permission; p == nil || !p.Cancelled || len(p.Options) != 1 {
		t.Fatalf("settled request = %+v", p)
	}
}

// askTurn asks before it acts and ends with the answer, or as cancelled.
func askTurn(_ protocol.Command, cmds <-chan protocol.Command, out *json.Encoder) bool {
	_ = out.Encode(protocol.Event{Type: protocol.EventPermissionRequested, Item: "permission-1",
		Tool:    &protocol.ToolCall{Kind: "execute", Title: "rm -rf build", Status: "pending"},
		Options: []protocol.PermissionOption{{ID: "allow", Name: "Allow once", Kind: "allow_once"}, {ID: "reject", Name: "Reject", Kind: "reject_once"}}})
	for c := range cmds {
		switch c.Type {
		case protocol.CommandPermissionReply:
			_ = out.Encode(protocol.Event{Type: protocol.EventPermissionResolved, Item: c.Item, Option: c.Option})
			_ = out.Encode(protocol.Event{Type: protocol.EventTurnEnded, StopReason: "end_turn"})
			return false
		case protocol.CommandCancel:
			_ = out.Encode(protocol.Event{Type: protocol.EventPermissionResolved, Item: "permission-1", Outcome: "cancelled"})
			_ = out.Encode(protocol.Event{Type: protocol.EventTurnEnded, StopReason: "cancelled"})
			return false
		}
	}
	return true
}

type notifications struct {
	mu  sync.Mutex
	got []session.Notification
}

func (n *notifications) Notify(x session.Notification) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.got = append(n.got, x)
}

func (n *notifications) kinds() []session.NotificationKind {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []session.NotificationKind
	for _, x := range n.got {
		out = append(out, x.Kind)
	}
	return out
}

// pendingRequest waits for the session's unanswered permission request.
func pendingRequest(t *testing.T, m *session.Manager, id string) session.Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tr, err := m.Transcript(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range tr.Events {
			if e.Type == session.EventPermissionRequested {
				return e
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no permission request")
	return session.Event{}
}

func TestPermissionRequestWaitsForReply(t *testing.T) {
	rt := &hostRuntime{turn: askTurn}
	notes := &notifications{}
	m, s := readyHostSession(t, rt, func(o *session.Options) { o.Notifier = notes })
	if err := m.Send(t.Context(), s.ID, "clean up"); err != nil {
		t.Fatal(err)
	}
	request := pendingRequest(t, m, s.ID)
	if request.Tool == nil || request.Tool.Title != "rm -rf build" || len(request.Permission.Options) != 2 {
		t.Fatalf("request = %+v", request)
	}
	if err := m.ReplyPermission(t.Context(), s.ID, request.ItemID, "maybe"); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("unknown option = %v", err)
	}
	if err := m.ReplyPermission(t.Context(), s.ID, "other", "allow"); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("unknown request = %v", err)
	}
	if err := m.ReplyPermission(t.Context(), s.ID, request.ItemID, "allow"); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	var resolved *session.Event
	for i, e := range tr.Events {
		if e.Type == session.EventPermissionResolved {
			resolved = &tr.Events[i]
		}
	}
	if resolved == nil || resolved.ItemID != request.ItemID || resolved.Permission.Selected != "allow" || resolved.Tool == nil {
		t.Fatalf("resolved = %+v", resolved)
	}
	if replies := rt.sent(protocol.CommandPermissionReply); len(replies) != 1 || replies[0].Item != "permission-1" {
		t.Fatalf("replies = %+v", replies)
	}
	if err := m.ReplyPermission(t.Context(), s.ID, request.ItemID, "allow"); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("reply after the turn = %v", err)
	}
	if got := notes.kinds(); len(got) != 2 || got[0] != session.NotifyApproval || got[1] != session.NotifyTurnEnded {
		t.Fatalf("notifications = %v", got)
	}
}

func TestCancelResolvesPermissionRequest(t *testing.T) {
	rt := &hostRuntime{turn: askTurn}
	notes := &notifications{}
	m, s := readyHostSession(t, rt, func(o *session.Options) { o.Notifier = notes })
	if err := m.Send(t.Context(), s.ID, "clean up"); err != nil {
		t.Fatal(err)
	}
	pendingRequest(t, m, s.ID)
	if err := m.Cancel(t.Context(), s.ID); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	last := tr.Events[len(tr.Events)-1]
	if last.Type != session.EventTurnEnded || last.StopReason != "cancelled" {
		t.Fatalf("last = %+v", last)
	}
	resolved := 0
	for _, e := range tr.Events {
		if e.Type == session.EventPermissionResolved {
			resolved++
			if !e.Permission.Cancelled {
				t.Fatalf("resolved = %+v", e)
			}
		}
	}
	if resolved != 1 {
		t.Fatalf("resolved %d times", resolved)
	}
	if got := notes.kinds(); len(got) != 1 || got[0] != session.NotifyApproval {
		t.Fatalf("notifications = %v", got)
	}
}

func TestPermissionRequestSettledWhenHarnessExits(t *testing.T) {
	rt := &hostRuntime{turn: func(c protocol.Command, cmds <-chan protocol.Command, out *json.Encoder) bool {
		_ = out.Encode(protocol.Event{Type: protocol.EventPermissionRequested, Item: "permission-1",
			Options: []protocol.PermissionOption{{ID: "allow", Name: "Allow", Kind: "allow_once"}}})
		return true
	}}
	m, s := readyHostSession(t, rt)
	if err := m.Send(t.Context(), s.ID, "go"); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	for _, e := range tr.Events {
		if e.Type == session.EventPermissionResolved && e.Permission.Cancelled {
			return
		}
	}
	t.Fatalf("request left unresolved: %+v", tr.Events)
}

func TestSetApprovalRestartsHarness(t *testing.T) {
	rt := &hostRuntime{turn: endTurn}
	m, s := readyHostSession(t, rt, func(o *session.Options) {
		o.Harnesses = map[string]session.Harness{session.HarnessOpenCode: modelHarness{}}
	})
	if got, _ := m.Get(t.Context(), s.ID); got.Approval != session.ApprovalAuto {
		t.Fatalf("default approval = %q", got.Approval)
	}
	if err := m.SetApproval(t.Context(), s.ID, "sometimes"); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("invalid approval = %v", err)
	}
	if err := m.SetApproval(t.Context(), s.ID, session.ApprovalAsk); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Get(t.Context(), s.ID); got.Approval != session.ApprovalAsk {
		t.Fatalf("approval = %q", got.Approval)
	}
	if err := m.Send(t.Context(), s.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	tr := idle(t, m, s.ID)
	if n := rt.startCount(); n != 2 {
		t.Fatalf("host starts = %d, want 2", n)
	}
	rt.mu.Lock()
	config := string(rt.starts[1].Config)
	rt.mu.Unlock()
	if config != `{"approval":"ask"}` {
		t.Fatalf("restarted config = %s", config)
	}
	changed := false
	for _, e := range tr.Events {
		changed = changed || (e.Type == session.EventApprovalChanged && e.Text == "ask")
	}
	if !changed {
		t.Fatalf("no approval_changed event: %+v", tr.Events)
	}
}

func TestTurnLookupAndRuntimeStop(t *testing.T) {
	m, s := readyHostSession(t, &hostRuntime{turn: endTurn})
	ctx, id := session.NewTurnContext(t.Context())
	if err := m.Send(ctx, s.ID, "example"); err != nil {
		t.Fatal(err)
	}
	idle(t, m, s.ID)
	turn, err := m.Turn(ctx, s.ID, id)
	if err != nil || turn.Status != "completed" {
		t.Fatalf("turn %+v %v", turn, err)
	}
	page, latest, err := m.EventPage(ctx, s.ID, 0, 1)
	if err != nil || len(page) != 2 || latest <= 2 {
		t.Fatalf("page=%d latest=%d err=%v", len(page), latest, err)
	}
	if err := m.CancelTurn(ctx, s.ID, "unknown00000"); !errors.Is(err, session.ErrNotFound) {
		t.Fatal(err)
	}
	if err := m.StopRuntime(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
}

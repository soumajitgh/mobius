package integration_test

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

// describeEvent names what matters about a transcript event, for comparisons.
func describeEvent(e sessionhttp.SessionEvent) string {
	parts := []string{e.Type}
	if e.Text != nil {
		parts = append(parts, *e.Text)
	}
	if e.Tool != nil && e.Tool.Status != nil {
		parts = append(parts, *e.Tool.Status)
	}
	if e.Permission != nil {
		switch {
		case e.Permission.Selected != nil:
			parts = append(parts, *e.Permission.Selected)
		case e.Permission.Cancelled != nil:
			parts = append(parts, "cancelled")
		}
	}
	if e.StopReason != nil {
		parts = append(parts, *e.StopReason)
	}
	return strings.Join(parts, ": ")
}

func (e lifecycleEnv) events(t *testing.T, id, query string) sessionhttp.SessionEventPage {
	t.Helper()
	return harness.Decode[sessionhttp.SessionEventPage](t, e.authed.Get(t, sessionsPath+"/"+id+"/events?"+query), http.StatusOK)
}

// expectEvents checks a session's whole transcript, as the API reports it.
func (e lifecycleEnv) expectEvents(t *testing.T, id string, want ...string) []sessionhttp.SessionEvent {
	t.Helper()
	page := e.events(t, id, "")
	got := make([]string, 0, len(page.Events))
	for i, event := range page.Events {
		if event.Seq != int64(i+1) {
			t.Fatalf("event %d has sequence %d", i, event.Seq)
		}
		got = append(got, describeEvent(event))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("transcript = %q, want %q", got, want)
	}
	return page.Events
}

func TestSessionTurnRecordsTranscript(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	proceed := make(chan struct{})
	env.Runner.SetTurn(func(turn *harness.Turn) error {
		read := protocol.ToolCall{Title: "Read README.md", Kind: "read", Status: "in_progress", Locations: []string{"README.md"}}
		turn.Emit(
			protocol.Event{Type: protocol.EventChunk, Kind: protocol.ChunkThought, Item: "1", Text: "Let me look."},
			protocol.Event{Type: protocol.EventPlan, Item: "plan", Plan: []protocol.PlanEntry{{Content: "Read", Status: "in_progress", Priority: "high"}}},
			protocol.Event{Type: protocol.EventToolCall, Item: "read", Tool: &read},
		)
		select {
		case <-proceed:
		case <-turn.Context.Done():
			return turn.Context.Err()
		}
		read.Status = "completed"
		read.Content = []protocol.ToolContent{
			{Type: "text", Text: "# Mobius"},
			{Type: "diff", Path: "README.md", OldText: "old", NewText: "new"},
		}
		turn.Emit(protocol.Event{Type: protocol.EventToolCall, Item: "read", Tool: &read})
		turn.Say("2", "All ")
		turn.Say("2", "good.")
		return nil
	})

	text := "  What is this?  "
	post := env.authed.WithIdempotencyKey("turn-key-1")
	resp := post.Post(t, sessionsPath+"/"+s.Id+"/turns", sessionhttp.SendMessageInput{Text: &text})
	turn := harness.Decode[sessionhttp.SessionTurn](t, resp, http.StatusAccepted)
	path := sessionsPath + "/" + s.Id + "/turns/" + turn.ID
	resp.ExpectHeader(t, "Location", path)
	if turn.SessionID != s.Id || turn.Status != "running" {
		t.Fatalf("turn = %+v", turn)
	}

	// While the turn runs, its status, session and stored events say so.
	env.WaitEvent(t, s.Id, session.EventToolCall, 0)
	if got := harness.Decode[sessionhttp.SessionTurn](t, env.authed.Get(t, path), http.StatusOK); got.Status != "running" || !got.CreatedAt.Equal(turn.CreatedAt) {
		t.Fatalf("turn = %+v, want %+v", got, turn)
	}
	if got := env.get(t, s.Id); got.Lifecycle != sessionhttp.SessionLifecycleWorking {
		t.Fatalf("lifecycle = %s, want working", got.Lifecycle)
	}
	if page := env.events(t, s.Id, ""); page.Lifecycle != sessionhttp.SessionLifecycleWorking || page.LatestSeq != 5 {
		t.Fatalf("event page = lifecycle %s, latest %d, want working at 5", page.Lifecycle, page.LatestSeq)
	}
	env.authed.Post(t, sessionsPath+"/"+s.Id+"/turns", map[string]any{"text": "me too"}).ExpectProblem(t, http.StatusConflict, "session_busy")

	close(proceed)
	if got := env.FinishTurn(t, env.authed, turn); got != "completed" {
		t.Fatalf("turn = %s", got)
	}
	events := env.expectEvents(t, s.Id,
		"user_message: What is this?", "turn_started", "agent_thought: Let me look.", "plan", "tool_call: in_progress",
		"tool_call: completed", "agent_message: All good.", "turn_ended: end_turn")
	if started, ended := events[1], events[7]; *started.ItemId != turn.ID || *ended.ItemId != turn.ID || started.Profile.Id != env.profile.ID {
		t.Fatalf("turn boundaries = %+v and %+v", started, ended)
	}
	if plan := *events[3].Plan; len(plan) != 1 || plan[0].Content != "Read" || *plan[0].Status != "in_progress" || *plan[0].Priority != "high" {
		t.Fatalf("plan = %+v", plan)
	}
	// The same item ID tells clients to replace the call with its final state.
	call := events[5]
	content := *call.Tool.Content
	if *call.ItemId != *events[4].ItemId || *call.Tool.Title != "Read README.md" || !slices.Equal(*call.Tool.Locations, []string{"README.md"}) ||
		len(content) != 2 || *content[0].Text != "# Mobius" || *content[1].Path != "README.md" || *content[1].OldText != "old" || *content[1].NewText != "new" {
		t.Fatalf("tool call = %+v", call)
	}

	// A retry with the same key returns the turn instead of sending the message again.
	again := harness.Decode[sessionhttp.SessionTurn](t,
		post.Post(t, sessionsPath+"/"+s.Id+"/turns", sessionhttp.SendMessageInput{Text: &text}), http.StatusAccepted)
	prompts := env.Runner.Commands(s.Id, protocol.CommandPrompt)
	if again.ID != turn.ID || len(prompts) != 1 || prompts[0].Text != "What is this?" {
		t.Fatalf("retry returned turn %s for prompts %+v, want %s and one prompt", again.ID, prompts, turn.ID)
	}
	post.Post(t, sessionsPath+"/"+s.Id+"/turns", map[string]any{"text": "other"}).ExpectProblem(t, http.StatusConflict, "idempotency_conflict")
}

func TestSessionEventsPaginate(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	if page := env.events(t, s.Id, ""); page.Events == nil || len(page.Events) != 0 || page.LatestSeq != 0 || page.HasMore {
		t.Fatalf("page of a new session = %+v, want it empty", page)
	}
	// An event longer than the API's limit of 64 KiB is cut between characters.
	long := "x" + strings.Repeat("é", 40<<10)
	env.Runner.SetTurn(func(turn *harness.Turn) error { turn.Say("1", long); return nil })
	env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "go"))

	for _, tc := range []struct {
		query string
		seqs  []int64
		more  bool
	}{
		{"limit=2", []int64{1, 2}, true},
		{"limit=2&after=2", []int64{3, 4}, false},
		{"limit=1&after=2", []int64{3}, true},
		{"after=4", nil, false},
		{"after=99", nil, false},
	} {
		page := env.events(t, s.Id, tc.query)
		var seqs []int64
		for _, e := range page.Events {
			seqs = append(seqs, e.Seq)
		}
		if !slices.Equal(seqs, tc.seqs) || page.HasMore != tc.more || page.LatestSeq != 4 || page.Lifecycle != sessionhttp.SessionLifecycleLive {
			t.Errorf("events %q = %v, more %t, latest %d, %s", tc.query, seqs, page.HasMore, page.LatestSeq, page.Lifecycle)
		}
	}
	message := env.events(t, s.Id, "after=2&limit=1").Events[0]
	if message.Truncated == nil || !*message.Truncated || *message.Text != long[:64<<10-1] {
		t.Fatalf("long message has %d bytes, want %d and the truncated mark", len(*message.Text), 64<<10-1)
	}

	path := sessionsPath + "/" + s.Id + "/events?"
	for _, after := range []string{"-1", "abc", ""} {
		env.authed.Get(t, path+"after="+after).ExpectProblem(t, http.StatusBadRequest, "invalid_cursor")
	}
	for _, limit := range []string{"0", "501"} {
		env.authed.Get(t, path+"limit="+limit).ExpectInvalid(t, map[string]string{"limit": "invalid"})
	}
}

func TestSessionTurnSendsReferences(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	// References are enough without text. Repeated ones are sent once.
	turn := harness.Decode[sessionhttp.SessionTurn](t, env.authed.Post(t, sessionsPath+"/"+s.Id+"/turns", map[string]any{
		"references": []map[string]any{
			{"path": "README.md", "kind": "file"},
			{"path": "src", "kind": "directory"},
			{"path": "README.md", "kind": "file"},
		},
	}), http.StatusAccepted)
	env.FinishTurn(t, env.authed, turn)

	want := []protocol.FileReference{{Path: "README.md", Kind: "file"}, {Path: "src", Kind: "directory"}}
	if prompts := env.Runner.Commands(s.Id, protocol.CommandPrompt); len(prompts) != 1 || !slices.Equal(prompts[0].References, want) {
		t.Fatalf("prompts = %+v, want references %+v", prompts, want)
	}
	stored := env.events(t, s.Id, "limit=1").Events[0].References
	if stored == nil || !slices.Equal(*stored, []sessionhttp.SessionFileReference{
		{Path: "README.md", Kind: sessionhttp.File}, {Path: "src", Kind: sessionhttp.Directory},
	}) {
		t.Fatalf("stored references = %+v", stored)
	}
}

func TestSessionTurnRejectsInvalidMessages(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	path := sessionsPath + "/" + s.Id + "/turns"
	reference := map[string]any{"path": "README.md", "kind": "file"}

	env.authed.Post(t, path, map[string]any{}).ExpectInvalid(t, map[string]string{"text": "required"})
	env.authed.Post(t, path, map[string]any{"text": " \n "}).ExpectInvalid(t, map[string]string{"text": "required"})
	env.authed.Post(t, path, map[string]any{"text": "hi", "references": slices.Repeat([]any{reference}, session.MaxMessageReferences+1)}).
		ExpectInvalid(t, map[string]string{"references": "max"})
	env.authed.Post(t, path, map[string]any{"text": "hi", "model": "other"}).ExpectInvalid(t, map[string]string{"body": "invalid"})
	for _, ref := range []map[string]any{
		{"path": "../secrets", "kind": "file"},
		{"path": "/etc/passwd", "kind": "file"},
		{"path": "README.md", "kind": "symlink"},
	} {
		env.authed.Post(t, path, map[string]any{"text": "hi", "references": []any{ref}}).ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	}
	// The message limit counts bytes, so accented text reaches it sooner.
	env.authed.Post(t, path, map[string]any{"text": strings.Repeat("é", 8<<10+1)}).
		ExpectProblem(t, http.StatusRequestEntityTooLarge, "message_too_large")
	env.authed.Post(t, path, map[string]any{"text": strings.Repeat("a", 64<<10)}).
		ExpectProblem(t, http.StatusRequestEntityTooLarge, "body_too_large")

	if events := env.transcript(t, s.Id); len(events) != 0 || len(env.Runner.Commands(s.Id, protocol.CommandPrompt)) != 0 {
		t.Fatalf("refused messages were recorded or sent: %+v", events)
	}
	env.authed.Get(t, path+"/abcdefghijkl").ExpectProblem(t, http.StatusNotFound, "not_found")
	env.authed.Get(t, path+"/Not-An-ID").ExpectProblem(t, http.StatusNotFound, "not_found")
	env.authed.Post(t, path+"/abcdefghijkl/cancel", nil).ExpectProblem(t, http.StatusNotFound, "not_found")
}

func TestSessionConcurrentTurnsStartOnce(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	started := env.holdTurns()
	var requests []func() *harness.Response
	for i := range 5 {
		requests = append(requests, func() *harness.Response {
			return env.authed.Post(t, sessionsPath+"/"+s.Id+"/turns", map[string]any{"text": fmt.Sprint("message ", i)})
		})
	}
	accepted := 0
	for _, resp := range harness.Concurrently(t, requests...) {
		if resp.StatusCode == http.StatusAccepted {
			accepted++
			continue
		}
		resp.ExpectProblem(t, http.StatusConflict, "session_busy")
	}
	harness.Receive(t, "the turn to start", started)
	if events := env.transcript(t, s.Id); accepted != 1 || len(events) != 2 {
		t.Fatalf("accepted %d turns and recorded %+v, want one turn", accepted, events)
	}
}

func TestSessionTurnFailures(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	run := func() string {
		t.Helper()
		return env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "go"))
	}

	// A turn the harness gives up on leaves the host running.
	env.Runner.SetTurn(func(turn *harness.Turn) error { turn.Fail("the model is overloaded"); return nil })
	if got := run(); got != "failed" || !env.Sessions.Live(s.Id) {
		t.Fatalf("turn = %s, live = %t, want a failed turn on a live host", got, env.Sessions.Live(s.Id))
	}

	// A crash keeps what the turn produced, and fails the tool call it left open.
	env.Runner.SetTurn(func(turn *harness.Turn) error {
		turn.Say("1", "Working on")
		turn.Emit(protocol.Event{Type: protocol.EventToolCall, Item: "sh", Tool: &protocol.ToolCall{Title: "make", Status: "in_progress"}})
		return errors.New("out of memory")
	})
	if got := run(); got != "failed" {
		t.Fatalf("turn = %s, want failed", got)
	}
	harness.Eventually(t, "the crashed host to end", func() bool { return !env.Sessions.Live(s.Id) })
	if got := env.get(t, s.Id); got.Lifecycle != sessionhttp.SessionLifecycleIdle || got.LastError != "" {
		t.Fatalf("session = %+v, want it idle and usable", got)
	}

	// The next turn starts a new host. When that fails, the turn reports why.
	env.Runner.SetTurn(nil)
	env.Runner.SetEnsureError(errors.New("docker is down"))
	if got := run(); got != "failed" {
		t.Fatalf("turn without a sandbox = %s, want failed", got)
	}
	env.Runner.SetEnsureError(nil)
	if got := run(); got != "completed" || len(env.Runner.Requests()) != 2 {
		t.Fatalf("turn = %s after %d starts, want completed after 2", got, len(env.Runner.Requests()))
	}

	env.expectEvents(t, s.Id,
		"user_message: go", "turn_started", "error: The turn failed: the model is overloaded", "turn_ended: error",
		"user_message: go", "turn_started", "agent_message: Working on", "tool_call: in_progress",
		"tool_call: failed", "error: The harness stopped: out of memory", "turn_ended: error",
		"user_message: go", "turn_started",
		"error: The sandbox could not run the harness. Check that Docker is running and try again.", "turn_ended: error",
		"user_message: go", "turn_started", "turn_ended: end_turn")
}

func TestSessionCancelTurn(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	// The harness stops without settling its tool call or its question.
	env.Runner.SetTurn(func(turn *harness.Turn) error {
		turn.Emit(
			protocol.Event{Type: protocol.EventToolCall, Item: "sh", Tool: &protocol.ToolCall{Title: "make", Status: "in_progress"}},
			protocol.Event{Type: protocol.EventPermissionRequested, Item: "ask", Options: []protocol.PermissionOption{{ID: "yes", Name: "Yes", Kind: "allow_once"}}},
		)
		if err := turn.WaitCancel(); err != nil {
			return err
		}
		turn.End("cancelled")
		return nil
	})
	turn := env.SendTurn(t, env.authed, s.Id, "work")
	env.WaitEvent(t, s.Id, session.EventPermissionRequested, 0)
	cancel := sessionsPath + "/" + s.Id + "/turns/" + turn.ID + "/cancel"
	env.authed.Post(t, cancel, nil).ExpectStatus(t, http.StatusNoContent)
	if got := env.FinishTurn(t, env.authed, turn); got != "cancelled" {
		t.Fatalf("turn = %s, want cancelled", got)
	}
	want := []string{
		"user_message: work", "turn_started", "tool_call: in_progress", "permission_requested",
		"tool_call: failed", "permission_resolved: cancelled", "turn_ended: cancelled",
	}
	env.expectEvents(t, s.Id, want...)

	// Cancelling an ended turn does nothing, even to a newer turn.
	started := env.holdTurns()
	next := env.SendTurn(t, env.authed, s.Id, "more")
	harness.Receive(t, "the next turn to start", started)
	env.authed.Post(t, cancel, nil).ExpectStatus(t, http.StatusNoContent)
	if n := len(env.Runner.Commands(s.Id, protocol.CommandCancel)); n != 1 || !env.Sessions.Running(s.Id) {
		t.Fatalf("host received %d cancels, running = %t, want the next turn to go on", n, env.Sessions.Running(s.Id))
	}
	env.authed.Post(t, sessionsPath+"/"+s.Id+"/turns/"+next.ID+"/cancel", nil).ExpectStatus(t, http.StatusNoContent)
	if got := env.FinishTurn(t, env.authed, next); got != "cancelled" {
		t.Fatalf("next turn = %s, want cancelled", got)
	}
	if n := len(env.Runner.Requests()); n != 1 {
		t.Fatalf("hosts started = %d, want cancelling to keep the first", n)
	}
}

func TestSessionCancelTurnBeforeHostIsReady(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	env.authed.Delete(t, sessionsPath+"/"+s.Id+"/runtime").ExpectStatus(t, http.StatusNoContent)
	held, release := env.Runner.HoldStarts(t)
	turn := env.SendTurn(t, env.authed, s.Id, "never mind")
	harness.Receive(t, "the host to start", held)
	env.authed.Post(t, sessionsPath+"/"+s.Id+"/turns/"+turn.ID+"/cancel", nil).ExpectStatus(t, http.StatusNoContent)
	release()
	if got := env.FinishTurn(t, env.authed, turn); got != "cancelled" {
		t.Fatalf("turn = %s, want cancelled", got)
	}
	if prompts := env.Runner.Commands(s.Id, protocol.CommandPrompt); len(prompts) != 0 {
		t.Fatalf("the harness received the cancelled message: %+v", prompts)
	}
	if got := env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "now")); got != "completed" {
		t.Fatalf("next turn = %s", got)
	}
}

func TestSessionPermissionReplies(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{Approval: new(sessionhttp.SessionApprovalAsk)})
	answers := make(chan string, 2)
	env.Runner.SetTurn(func(turn *harness.Turn) error {
		for _, item := range []string{"first", "second"} {
			answer, err := turn.AskPermission(item, protocol.ToolCall{Title: "Run " + item, Kind: "execute"},
				protocol.PermissionOption{ID: "yes", Name: "Allow", Kind: "allow_once"},
				protocol.PermissionOption{ID: "no", Name: "Reject", Kind: "reject_once"})
			if err != nil {
				return err
			}
			answers <- answer
		}
		return nil
	})
	reply := func(item, option string) *harness.Response {
		t.Helper()
		return env.authed.Patch(t, sessionsPath+"/"+s.Id+"/permissions/"+item, sessionhttp.ReplyPermissionInput{OptionId: option})
	}
	turn := env.SendTurn(t, env.authed, s.Id, "run both")
	first := env.WaitEvent(t, s.Id, session.EventPermissionRequested, 0)

	asked := env.events(t, s.Id, "after=2").Events[0]
	if *asked.ItemId != first.ItemID || *asked.Tool.Title != "Run first" || !slices.Equal(asked.Permission.Options, []sessionhttp.SessionPermissionOption{
		{Id: "yes", Name: "Allow", Kind: "allow_once", Allows: true},
		{Id: "no", Name: "Reject", Kind: "reject_once"},
	}) {
		t.Fatalf("permission request = %+v", asked)
	}

	// Answers that are not on offer never reach the harness, and the request stays open.
	reply(first.ItemID, " ").ExpectInvalid(t, map[string]string{"option_id": "required"})
	reply("unknown", "yes").ExpectProblem(t, http.StatusConflict, "permission_already_resolved")
	if resp := reply(first.ItemID, "always"); resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("unoffered answer = %d, want it refused", resp.StatusCode)
	}
	if sent := env.Runner.Commands(s.Id, protocol.CommandPermissionReply); len(sent) != 0 {
		t.Fatalf("the harness received %+v", sent)
	}

	reply(first.ItemID, "yes").ExpectStatus(t, http.StatusNoContent)
	if got := harness.Receive(t, "the first answer", answers); got != "yes" {
		t.Fatalf("first answer = %q", got)
	}
	second := env.WaitEvent(t, s.Id, session.EventPermissionRequested, first.Seq)
	// The turn still runs, but the first request is settled.
	reply(first.ItemID, "no").ExpectProblem(t, http.StatusConflict, "permission_already_resolved")
	reply(second.ItemID, "no").ExpectStatus(t, http.StatusNoContent)
	if got := harness.Receive(t, "the second answer", answers); got != "no" {
		t.Fatalf("second answer = %q", got)
	}
	if got := env.FinishTurn(t, env.authed, turn); got != "completed" {
		t.Fatalf("turn = %s", got)
	}
	reply(second.ItemID, "no").ExpectProblem(t, http.StatusConflict, "permission_already_resolved")

	env.expectEvents(t, s.Id, "user_message: run both", "turn_started",
		"permission_requested", "permission_resolved: yes", "permission_requested", "permission_resolved: no", "turn_ended: end_turn")
}

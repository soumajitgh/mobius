package integration_test

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/coder/websocket"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

func bearerHeader(token string) http.Header {
	return http.Header{"Authorization": {"Bearer " + token}}
}

// readFrames reads stream frames up to the first one that last accepts.
func readFrames(t *testing.T, ws *harness.WSConn, last func(sessionhttp.SessionStreamFrame) bool) []sessionhttp.SessionStreamFrame {
	t.Helper()
	var frames []sessionhttp.SessionStreamFrame
	for {
		var frame sessionhttp.SessionStreamFrame
		ws.ReadJSON(t, harness.WaitTimeout, &frame)
		frames = append(frames, frame)
		if last(frame) {
			return frames
		}
	}
}

func isStatus(want sessionhttp.SessionLifecycle) func(sessionhttp.SessionStreamFrame) bool {
	return func(f sessionhttp.SessionStreamFrame) bool {
		return f.Frame == sessionhttp.Status && f.Session.Lifecycle == want
	}
}

func isEvent(typ string) func(sessionhttp.SessionStreamFrame) bool {
	return func(f sessionhttp.SessionStreamFrame) bool { return f.Event != nil && f.Event.Type == typ }
}

// storedEvents describes the stored events among frames.
func storedEvents(frames []sessionhttp.SessionStreamFrame) []string {
	var out []string
	for _, f := range frames {
		if f.Frame == sessionhttp.Event {
			out = append(out, strconv.FormatInt(f.Event.Seq, 10)+" "+describeEvent(*f.Event))
		}
	}
	return out
}

func TestSessionStreamReplaysAndFollows(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	path := sessionsPath + "/" + s.Id + "/stream"
	env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "one"))

	// A new stream opens with the session, then replays what is stored.
	ws := env.MustDialWS(t, path, bearerHeader(env.token))
	frames := readFrames(t, ws, isEvent("turn_ended"))
	if first := frames[0]; first.Frame != sessionhttp.Snapshot || first.Session.Id != s.Id || first.Session.Lifecycle != sessionhttp.SessionLifecycleLive || *first.LatestSeq != 0 {
		t.Fatalf("first frame = %+v, want a snapshot", first)
	}
	if got, want := storedEvents(frames), []string{"1 user_message: one", "2 turn_started", "3 turn_ended: end_turn"}; !slices.Equal(got, want) {
		t.Fatalf("replayed %q, want %q", got, want)
	}

	// Then it follows the next turn: streamed text and tool progress first, stored events after.
	proceed := make(chan struct{})
	env.Runner.SetTurn(func(turn *harness.Turn) error {
		select {
		case <-proceed:
		case <-turn.Context.Done():
			return turn.Context.Err()
		}
		tool := protocol.ToolCall{Title: "make", Status: "pending"}
		for _, status := range []string{"pending", "in_progress", "completed"} {
			tool.Status = status
			turn.Emit(protocol.Event{Type: protocol.EventToolCall, Item: "sh", Tool: &tool})
		}
		turn.Say("1", "Hel")
		turn.Say("1", "lo")
		return nil
	})
	env.SendTurn(t, env.authed, s.Id, "two")
	working := readFrames(t, ws, isStatus(sessionhttp.SessionLifecycleWorking))
	close(proceed)
	rest := readFrames(t, ws, isStatus(sessionhttp.SessionLifecycleLive))
	if got, want := storedEvents(append(working, rest...)), []string{
		"4 user_message: two", "5 turn_started", "6 tool_call: pending", "7 tool_call: completed", "8 agent_message: Hello", "9 turn_ended: end_turn",
	}; !slices.Equal(got, want) {
		t.Fatalf("followed %q, want %q", got, want)
	}
	var streamed, progress string
	for _, f := range rest {
		switch f.Frame {
		case sessionhttp.Delta:
			streamed += *f.Event.Text
		case sessionhttp.Transient:
			progress += describeEvent(*f.Event)
		}
		if (f.Frame == sessionhttp.Delta || f.Frame == sessionhttp.Transient) && f.Event.Seq != 0 {
			t.Fatalf("frame %+v has a sequence number, but is not stored", f)
		}
	}
	if streamed != "Hello" || progress != "tool_call: in_progress" {
		t.Fatalf("streamed text %q and progress %q", streamed, progress)
	}

	// Reconnecting with the last sequence number skips everything before it.
	resumed := env.MustDialWS(t, path+"?after=8", bearerHeader(env.token))
	frames = readFrames(t, resumed, isEvent("turn_ended"))
	if got := storedEvents(frames); *frames[0].LatestSeq != 8 || !slices.Equal(got, []string{"9 turn_ended: end_turn"}) {
		t.Fatalf("resumed at %d with %q", *frames[0].LatestSeq, got)
	}
}

func TestSessionStreamReportsSessionChanges(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	path := sessionsPath + "/" + s.Id
	ws := env.MustDialWS(t, path+"/stream", bearerHeader(env.token))
	readFrames(t, ws, func(f sessionhttp.SessionStreamFrame) bool { return f.Frame == sessionhttp.Snapshot })

	env.authed.Patch(t, path, map[string]any{"title": "Renamed"}).ExpectStatus(t, http.StatusOK)
	frames := readFrames(t, ws, func(f sessionhttp.SessionStreamFrame) bool {
		return f.Frame == sessionhttp.Status && f.Session.Title == "Renamed"
	})
	if !slices.ContainsFunc(frames, func(f sessionhttp.SessionStreamFrame) bool {
		return f.Frame == sessionhttp.Transient && describeEvent(*f.Event) == "title_changed: Renamed"
	}) {
		t.Fatalf("frames after renaming = %+v, want title_changed", frames)
	}

	env.Runner.EmitTo(t, s.Id, protocol.Event{Type: protocol.EventCommandsUpdated, Commands: []protocol.AvailableCommand{{Name: "deploy"}}})
	frames = readFrames(t, ws, isEvent("commands_updated"))
	if commands := frames[len(frames)-1].Event.Commands; commands == nil || len(*commands) != 1 || (*commands)[0].Name != "deploy" {
		t.Fatalf("commands = %+v", commands)
	}

	// The restart goes through starting to live, without a transcript event.
	env.authed.Delete(t, path+"/runtime").ExpectStatus(t, http.StatusNoContent)
	held, release := env.Runner.HoldStarts(t)
	env.authed.Put(t, path+"/runtime", nil).ExpectStatus(t, http.StatusAccepted)
	harness.Receive(t, "the host to start", held)
	readFrames(t, ws, isStatus(sessionhttp.SessionLifecycleStarting))
	release()
	if stored := storedEvents(readFrames(t, ws, isStatus(sessionhttp.SessionLifecycleLive))); len(stored) != 0 {
		t.Fatalf("restarting recorded %q", stored)
	}
}

func TestSessionStreamAuthenticatesFirstMessage(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	path := sessionsPath + "/" + s.Id + "/stream"
	auth := `{"type":"auth","token":"` + env.token + `"}`

	// Browsers cannot set headers on a WebSocket, so they send the token first.
	ws := env.MustDialWS(t, path, http.Header{"Origin": {env.Server.URL}})
	ws.WriteText(t, harness.WaitTimeout, auth)
	readFrames(t, ws, func(f sessionhttp.SessionStreamFrame) bool {
		return f.Frame == sessionhttp.Snapshot && f.Session.Id == s.Id
	})
	// After that the stream takes no messages.
	ws.WriteText(t, harness.WaitTimeout, auth)
	if code := ws.ExpectClose(t, harness.WaitTimeout); code != websocket.StatusPolicyViolation {
		t.Fatalf("close after a second message = %d, want %d", code, websocket.StatusPolicyViolation)
	}

	for _, tc := range []struct {
		name, path, message string
		want                websocket.StatusCode
	}{
		{"wrong token", path, `{"type":"auth","token":"nope"}`, 4001},
		{"empty token", path, `{"type":"auth"}`, 4001},
		{"other message", path, `{"type":"hello","token":"` + env.token + `"}`, 4001},
		{"unknown session", sessionsPath + "/abcdefghijkl/stream", auth, 4004},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := env.MustDialWS(t, tc.path, nil)
			ws.WriteText(t, harness.WaitTimeout, tc.message)
			if code := ws.ExpectClose(t, harness.WaitTimeout); code != tc.want {
				t.Fatalf("close = %d, want %d", code, tc.want)
			}
		})
	}
}

func TestSessionStreamRefusesUpgrades(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	unknown := sessionsPath + "/abcdefghijkl/stream"
	refuse := func(path string, headers http.Header, status int, code string) *harness.Response {
		t.Helper()
		_, resp, err := app.DialWS(t, path, headers)
		if err == nil || resp == nil {
			t.Fatalf("dial %s = %v, want a refused upgrade", path, err)
		}
		resp.ExpectProblem(t, status, code)
		return resp
	}
	refuse(unknown, nil, http.StatusConflict, "onboarding_required")

	_, pair, _ := app.BootstrapAndLogin(t)
	bearer := bearerHeader(pair.AccessToken)
	refuse(unknown, bearer, http.StatusNotFound, "not_found")
	refuse(sessionsPath+"/Not-An-ID/stream", bearer, http.StatusNotFound, "not_found")
	for _, after := range []string{"-1", "abc"} {
		refuse(unknown+"?after="+after, bearer, http.StatusBadRequest, "invalid_cursor")
	}
	foreign := bearer.Clone()
	foreign.Set("Origin", "https://evil.example.com")
	refuse(unknown, foreign, http.StatusForbidden, "origin_forbidden")

	resp := refuse(unknown, bearerHeader("not-a-valid-jwt"), http.StatusUnauthorized, "invalid_credentials")
	if got := resp.Header.Get("WWW-Authenticate"); !strings.Contains(got, `error="invalid_token"`) {
		t.Fatalf("WWW-Authenticate = %q", got)
	}
}

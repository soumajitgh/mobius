package integration_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

func TestSessionUpdateTitleAndStar(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	patch := func(in sessionhttp.UpdateSessionInput) sessionhttp.Session {
		t.Helper()
		got := harness.Decode[sessionhttp.Session](t, env.authed.Patch(t, sessionsPath+"/"+s.Id, in), http.StatusOK)
		if reread := env.get(t, s.Id); reread.Title != got.Title || reread.Starred != got.Starred {
			t.Fatalf("read %q, starred %t after the update returned %q, starred %t", reread.Title, reread.Starred, got.Title, got.Starred)
		}
		return got
	}
	starredAt := func() string {
		t.Helper()
		var at string
		if err := env.DB.WithContext(t.Context()).Raw("SELECT starred_at FROM project_sessions WHERE id = ?", s.Id).Scan(&at).Error; err != nil {
			t.Fatalf("read starred_at: %v", err)
		}
		return at
	}

	// Titles lose surrounding space and repeated spaces. The limit counts characters, not bytes.
	if got := patch(sessionhttp.UpdateSessionInput{Title: new("  Fix   the login\tpage ")}); got.Title != "Fix the login page" || got.Starred {
		t.Fatalf("session = %+v", got)
	}
	long := strings.Repeat("é", session.MaxTitleLength)
	if got := patch(sessionhttp.UpdateSessionInput{Title: &long, Starred: new(true)}); got.Title != long || !got.Starred {
		t.Fatalf("session = %+v", got)
	}

	// Starring again keeps the session's place among the starred ones.
	first := starredAt()
	patch(sessionhttp.UpdateSessionInput{Starred: new(true)})
	if again := starredAt(); first == "" || again != first {
		t.Fatalf("starred_at = %q after starring again, want %q", again, first)
	}
	if got := patch(sessionhttp.UpdateSessionInput{Starred: new(false)}); got.Starred || got.Title != long {
		t.Fatalf("session = %+v, want only the star gone", got)
	}

	// An empty update changes nothing, and none of this restarts the host.
	updated := env.get(t, s.Id).UpdatedAt
	if got := patch(sessionhttp.UpdateSessionInput{}); !got.UpdatedAt.Equal(updated) || got.Lifecycle != sessionhttp.SessionLifecycleLive {
		t.Fatalf("empty update changed the session: %+v", got)
	}
	if len(env.Runner.Requests()) != 1 || len(env.transcript(t, s.Id)) != 0 {
		t.Fatal("renaming or starring restarted the host or wrote to the transcript")
	}
}

func TestSessionUpdateProfileAndApproval(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{Harness: new(httpkit.Claude)})
	path := sessionsPath + "/" + s.Id

	// Claude Code switches models without a restart.
	got := harness.Decode[sessionhttp.Session](t, env.authed.Patch(t, path, sessionhttp.UpdateSessionInput{ProfileId: &env.secondProfile.ID}), http.StatusOK)
	if *got.ProfileId != env.secondProfile.ID || got.Lifecycle != sessionhttp.SessionLifecycleLive {
		t.Fatalf("session = %+v", got)
	}
	switches := env.Runner.Commands(s.Id, protocol.CommandSetModel)
	if len(switches) != 1 || switches[0].Model != env.secondProfile.Model {
		t.Fatalf("model switches = %+v, want one to %s", switches, env.secondProfile.Model)
	}
	env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "on the new model"))
	if n := len(env.Runner.Requests()); n != 1 {
		t.Fatalf("hosts started = %d, want the switched one to go on", n)
	}

	// The approval policy is a launch setting, so the next turn needs a new host.
	got = harness.Decode[sessionhttp.Session](t, env.authed.Patch(t, path, sessionhttp.UpdateSessionInput{Approval: new(sessionhttp.SessionApprovalAsk)}), http.StatusOK)
	if got.Approval != sessionhttp.SessionApprovalAsk || *got.ProfileId != env.secondProfile.ID || got.Lifecycle != sessionhttp.SessionLifecycleIdle {
		t.Fatalf("session = %+v", got)
	}
	env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "ask first"))
	requests := env.Runner.Requests()
	if last := requests[len(requests)-1]; len(requests) != 2 || last.Agent != "default" || last.Model != env.secondProfile.Model {
		t.Fatalf("last of %d starts = agent %q, model %q", len(requests), last.Agent, last.Model)
	}

	// The transcript records both changes, and each turn names its profile.
	var changes []string
	for _, e := range env.transcript(t, s.Id) {
		switch e.Type {
		case session.EventProfileChanged:
			changes = append(changes, "profile "+e.Profile.ID+" "+e.Profile.Model)
		case session.EventApprovalChanged:
			changes = append(changes, "approval "+e.Text)
		case session.EventTurnStarted:
			changes = append(changes, "turn "+e.Profile.ID)
		}
	}
	second := env.secondProfile
	if want := []string{"profile " + second.ID + " " + second.Model, "turn " + second.ID, "approval ask", "turn " + second.ID}; !slices.Equal(changes, want) {
		t.Fatalf("transcript = %q, want %q", changes, want)
	}
}

func TestSessionUpdateRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	if _, err := env.LLM.SaveAPIKey(t.Context(), env.owner, llm.APIKeyInput{
		ID: "openai-test", Name: "OpenAI Test", Provider: "openai", Key: "sk-openai-integration-test-key",
	}); err != nil {
		t.Fatalf("save OpenAI key: %v", err)
	}
	// Codex supports neither the ask policy nor Anthropic profiles.
	s := env.create(t, sessionhttp.CreateSessionInput{Harness: new(httpkit.Codex)})
	for _, tc := range []struct {
		name   string
		body   map[string]any
		fields map[string]string
	}{
		{"blank title", map[string]any{"title": " \t "}, map[string]string{"title": "required"}},
		{"long title", map[string]any{"title": strings.Repeat("a", session.MaxTitleLength+1)}, map[string]string{"title": "max"}},
		{"control character in title", map[string]any{"title": "a\u0007b"}, map[string]string{"body": "invalid"}},
		{"unknown approval", map[string]any{"approval": "never"}, map[string]string{"approval": "invalid"}},
		{"approval the harness cannot run", map[string]any{"approval": "ask"}, map[string]string{"approval": "invalid"}},
		{"blank profile", map[string]any{"profile_id": " "}, map[string]string{"profile_id": "required"}},
		{"unknown profile", map[string]any{"profile_id": "missing"}, map[string]string{"profile_id": "invalid"}},
		{"profile the harness cannot run", map[string]any{"profile_id": env.profile.ID}, map[string]string{"profile_id": "invalid"}},
		{
			"valid field next to invalid ones",
			map[string]any{"starred": true, "title": "", "approval": "never"},
			map[string]string{"title": "required", "approval": "invalid"},
		},
		{"harness", map[string]any{"harness": "claude"}, map[string]string{"body": "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env.authed.Patch(t, sessionsPath+"/"+s.Id, tc.body).ExpectInvalid(t, tc.fields)
		})
	}
	got := env.get(t, s.Id)
	if got.Title != s.Title || got.Approval != s.Approval || *got.ProfileId != *s.ProfileId || got.Starred || !got.UpdatedAt.Equal(s.UpdatedAt) {
		t.Fatalf("rejected updates changed the session from %+v to %+v", s, got)
	}
}

func TestSessionUpdateDuringTurn(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	path := sessionsPath + "/" + s.Id
	started := env.holdTurns()
	turn := env.SendTurn(t, env.authed, s.Id, "work")
	harness.Receive(t, "the turn to start", started)

	for _, body := range []map[string]any{
		{"profile_id": env.secondProfile.ID},
		{"approval": "ask"},
		// The title must not be saved without the rest.
		{"approval": "ask", "title": "Half applied"},
	} {
		env.authed.Patch(t, path, body).ExpectProblem(t, http.StatusConflict, "session_busy")
	}
	env.authed.Delete(t, path+"/runtime").ExpectProblem(t, http.StatusConflict, "session_busy")
	env.authed.Put(t, path+"/runtime", nil).ExpectProblem(t, http.StatusConflict, "session_busy")
	if got := env.get(t, s.Id); got.Title != s.Title || got.Approval != s.Approval || *got.ProfileId != *s.ProfileId {
		t.Fatalf("refused updates changed the session: %+v", got)
	}

	// Repeating the current settings is not a change, so it is fine now.
	got := harness.Decode[sessionhttp.Session](t, env.authed.Patch(t, path, sessionhttp.UpdateSessionInput{
		Title: new("Renamed"), Starred: new(true), ProfileId: s.ProfileId, Approval: &s.Approval,
	}), http.StatusOK)
	if got.Title != "Renamed" || !got.Starred || got.Lifecycle != sessionhttp.SessionLifecycleWorking {
		t.Fatalf("session = %+v", got)
	}

	env.authed.Post(t, path+"/turns/"+turn.ID+"/cancel", nil).ExpectStatus(t, http.StatusNoContent)
	env.WaitSessionIdle(t, s.Id)
	env.authed.Patch(t, path, map[string]any{"approval": "ask"}).ExpectStatus(t, http.StatusOK)
}

func TestSessionNeedsNewProfileAfterDeletion(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{ProfileId: &env.secondProfile.ID})
	path := sessionsPath + "/" + s.Id

	env.authed.Delete(t, "/api/v1/profiles/"+env.secondProfile.ID).ExpectStatus(t, http.StatusNoContent)
	if got := env.get(t, s.Id); got.ProfileId != nil {
		t.Fatalf("profile = %q, want null", *got.ProfileId)
	}
	env.authed.Post(t, path+"/turns", map[string]any{"text": "hi"}).ExpectProblem(t, http.StatusConflict, "profile_required")
	if events := env.transcript(t, s.Id); len(events) != 0 {
		t.Fatalf("transcript = %+v, want the message refused", events)
	}

	env.authed.Patch(t, path, map[string]any{"profile_id": env.profile.ID}).ExpectStatus(t, http.StatusOK)
	if got := env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "hi")); got != "completed" {
		t.Fatalf("turn on the new profile = %s", got)
	}
}

func TestSessionTurnUsesEditedProfile(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	edited := env.profile
	edited.Thinking = "high"
	if err := env.LLM.UpdateProfile(t.Context(), env.owner, edited); err != nil {
		t.Fatalf("edit profile: %v", err)
	}
	if got := env.FinishTurn(t, env.authed, env.SendTurn(t, env.authed, s.Id, "think")); got != "completed" {
		t.Fatalf("turn = %s", got)
	}
	// The harness reads its settings at start, so the running one is replaced.
	requests := env.Runner.Requests()
	if len(requests) != 2 || strings.Contains(string(requests[0].Config), `"effort":"high"`) || !strings.Contains(string(requests[1].Config), `"effort":"high"`) {
		t.Fatalf("%d starts, want a second one with the edited profile", len(requests))
	}
}

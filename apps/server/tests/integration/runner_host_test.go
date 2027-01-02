package integration_test

import (
	"net/http"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

// TestFakeRunnerHost checks the scripted host that session suites build on.
func TestFakeRunnerHost(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, authed, "host")
	app.Runner.SetReady(func(_ protocol.StartRequest, ready *protocol.Event) { ready.Harness = "OpenCode 9.9.9" })
	s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id})
	if s.Lifecycle != sessionhttp.SessionLifecycleLive || s.HarnessVersion != "OpenCode 9.9.9" {
		t.Fatalf("session = %+v, want a live OpenCode 9.9.9 host", s)
	}

	prompt := func(text string) sessionhttp.SessionTurn {
		t.Helper()
		return harness.Decode[sessionhttp.SessionTurn](t,
			authed.Post(t, "/api/v1/sessions/"+s.Id+"/turns", sessionhttp.SendMessageInput{Text: &text}), http.StatusAccepted)
	}
	status := func(turn sessionhttp.SessionTurn) string {
		t.Helper()
		app.WaitSessionIdle(t, s.Id)
		return harness.Decode[sessionhttp.SessionTurn](t,
			authed.Get(t, "/api/v1/sessions/"+s.Id+"/turns/"+turn.ID), http.StatusOK).Status
	}

	// Without a script, turns simply complete.
	if got := status(prompt("hello")); got != "completed" {
		t.Fatalf("default turn = %s, want completed", got)
	}

	// A script can ask for permission and sees the answer.
	asked, answers := make(chan struct{}), make(chan string, 1)
	app.Runner.SetTurn(func(turn *harness.Turn) error {
		close(asked)
		option, err := turn.AskPermission("perm-1", protocol.ToolCall{Title: "Run tests", Kind: "execute"},
			protocol.PermissionOption{ID: "allow_once", Name: "Allow once", Kind: "allow_once"})
		answers <- option
		return err
	})
	turn := prompt("run the tests")
	harness.Receive(t, "the permission request", asked)
	request := app.WaitEvent(t, s.Id, session.EventPermissionRequested, 0)
	authed.Patch(t, "/api/v1/sessions/"+s.Id+"/permissions/"+request.ItemID, sessionhttp.ReplyPermissionInput{
		OptionId: "allow_once",
	}).ExpectStatus(t, http.StatusNoContent)
	if got := harness.Receive(t, "the answer", answers); got != "allow_once" || status(turn) != "completed" {
		t.Fatalf("permission answer = %q", got)
	}

	// A script can wait to be cancelled.
	started := make(chan struct{})
	app.Runner.SetTurn(func(turn *harness.Turn) error {
		close(started)
		if err := turn.WaitCancel(); err != nil {
			return err
		}
		turn.End("cancelled")
		return nil
	})
	turn = prompt("work for a long time")
	harness.Receive(t, "the turn to start", started)
	authed.Post(t, "/api/v1/sessions/"+s.Id+"/turns/"+turn.ID+"/cancel", nil).ExpectStatus(t, http.StatusNoContent)
	if got := status(turn); got != "cancelled" {
		t.Fatalf("cancelled turn = %s", got)
	}
	if got := len(app.Runner.Commands(s.Id, protocol.CommandPrompt)); got != 3 {
		t.Fatalf("host received %d prompts, want 3", got)
	}
}

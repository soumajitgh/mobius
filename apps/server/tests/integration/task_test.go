package integration_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	taskhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/task/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const tasksPath = "/api/v1/tasks"

// taskApp is a signed-in account with a project on a machine that has room for
// eight tasks.
type taskApp struct {
	*harness.App
	host    *harness.FakeTaskHost
	authed  *harness.Client
	owner   uuid.UUID
	project projecthttp.Project
}

func newTaskApp(t *testing.T, mode httpkit.TaskMode) taskApp {
	t.Helper()
	host := harness.NewFakeTaskHost()
	app := harness.New(t, harness.WithTaskHost(host))
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	a := taskApp{App: app, host: host, authed: authed, owner: owner.Id, project: app.CreateProject(t, authed, "queue")}
	a.setMode(t, mode)
	return a
}

func (a taskApp) setMode(t *testing.T, mode httpkit.TaskMode) {
	t.Helper()
	a.authed.Patch(t, preferencesPath, identityhttp.UpdateAccountPreferencesInput{TaskMode: &mode}).ExpectStatus(t, http.StatusOK)
}

func (a taskApp) newSession(t *testing.T) sessionhttp.Session {
	t.Helper()
	return a.CreateSession(t, a.authed, sessionhttp.CreateSessionInput{ProjectId: a.project.Id})
}

// post sends an enqueue request with its own idempotency key.
func (a taskApp) post(t *testing.T, sessionID, prompt string) *harness.Response {
	t.Helper()
	return a.authed.WithIdempotencyKey(uuid.NewString()).
		Post(t, tasksPath, taskhttp.TaskInput{SessionId: sessionID, Prompt: prompt})
}

func (a taskApp) enqueue(t *testing.T, sessionID, prompt string) taskhttp.AgentTask {
	t.Helper()
	return harness.Decode[taskhttp.AgentTask](t, a.post(t, sessionID, prompt), http.StatusAccepted)
}

// seed queues a task without using up the account's write limit.
func (a taskApp) seed(t *testing.T, sessionID, prompt string) session.Task {
	t.Helper()
	task, err := a.Sessions.EnqueueTask(t.Context(), a.owner, sessionID, prompt, uuid.NewString())
	if err != nil {
		t.Fatalf("seed task %q: %v", prompt, err)
	}
	return task
}

func (a taskApp) get(t *testing.T, id string) taskhttp.AgentTask {
	t.Helper()
	return harness.Decode[taskhttp.AgentTask](t, a.authed.Get(t, tasksPath+"/"+id), http.StatusOK)
}

func (a taskApp) queue(t *testing.T) taskhttp.TaskBoard {
	t.Helper()
	return harness.Decode[taskhttp.TaskBoard](t, a.authed.Get(t, tasksPath+"/queue"), http.StatusOK)
}

// list returns the prompts on a page of tasks, and its next cursor.
func (a taskApp) list(t *testing.T, query string) ([]string, string) {
	t.Helper()
	page := harness.Decode[taskhttp.TaskList](t, a.authed.Get(t, tasksPath+"?"+query), http.StatusOK)
	prompts := []string{}
	for _, item := range page.Items {
		prompts = append(prompts, item.Prompt)
	}
	if page.NextCursor == nil {
		return prompts, ""
	}
	return prompts, *page.NextCursor
}

func (a taskApp) sendTurn(t *testing.T, sessionID, text string) *harness.Response {
	t.Helper()
	return a.authed.Post(t, "/api/v1/sessions/"+sessionID+"/turns", sessionhttp.SendMessageInput{Text: &text})
}

// prompts returns what the session's harness was asked to do, in order.
func (a taskApp) prompts(sessionID string) []string {
	out := []string{}
	for _, c := range a.Runner.Commands(sessionID, protocol.CommandPrompt) {
		out = append(out, c.Text)
	}
	return out
}

func (a taskApp) expectPrompts(t *testing.T, sessionID string, want ...string) {
	t.Helper()
	if got := a.prompts(sessionID); !slices.Equal(got, want) {
		t.Fatalf("session %s received prompts %q, want %q", sessionID, got, want)
	}
}

// storedStatus reads a task's status from the database.
func (a taskApp) storedStatus(t *testing.T, id string) string {
	t.Helper()
	var status string
	if err := a.DB.WithContext(t.Context()).Raw(`SELECT status FROM agent_tasks WHERE id = ?`, id).Scan(&status).Error; err != nil {
		t.Fatalf("read stored task: %v", err)
	}
	return status
}

func (a taskApp) countTasks(t *testing.T, where string, args ...any) int {
	t.Helper()
	var n int
	if err := a.DB.WithContext(t.Context()).Raw(`SELECT count(*) FROM agent_tasks WHERE `+where, args...).Scan(&n).Error; err != nil {
		t.Fatalf("count stored tasks: %v", err)
	}
	return n
}

// holdTurns makes each turn report its prompt and run until release gets a value.
func (a taskApp) holdTurns() (started chan string, release chan struct{}) {
	started, release = make(chan string, 16), make(chan struct{})
	a.Runner.SetTurn(func(turn *harness.Turn) error {
		started <- turn.Prompt.Text
		select {
		case <-release:
			return nil
		case <-turn.Context.Done():
			return turn.Context.Err()
		}
	})
	return started, release
}

func expectStarted(t *testing.T, started <-chan string, want string) {
	t.Helper()
	if got := harness.Receive(t, "the turn of "+want, started); got != want {
		t.Fatalf("turn of %q started, want %q", got, want)
	}
}

func TestTaskQueueReportsCapacityAndHold(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	expect := func(t *testing.T, want taskhttp.TaskBoard) {
		t.Helper()
		if got := a.queue(t); got != want {
			t.Fatalf("queue = %+v, want %+v", got, want)
		}
	}
	expect(t, taskhttp.TaskBoard{Mode: httpkit.TaskModePaused, Hold: "Queue paused"})
	for mode, capacity := range map[httpkit.TaskMode]int{
		httpkit.TaskModeOne: 1, httpkit.TaskModeTwo: 2, httpkit.TaskModeFour: 4, httpkit.TaskModeAuto: 8,
	} {
		a.setMode(t, mode)
		expect(t, taskhttp.TaskBoard{Mode: mode, Capacity: capacity})
	}

	a.setMode(t, httpkit.TaskModeAuto)
	for _, tc := range []struct {
		name     string
		snapshot monitoring.Snapshot
		capacity int
		hold     string
	}{
		// 15% of 16 GiB stays free, which leaves room for three 4 GiB sandboxes.
		{"smaller machine", monitoring.Snapshot{Host: &monitoring.Host{MemTotal: 16 << 30}}, 3, ""},
		{"busy processor", monitoring.Snapshot{Host: &monitoring.Host{MemTotal: 64 << 30, CPU: 80}}, 8, "High CPU load"},
		{"long run queue", monitoring.Snapshot{Host: &monitoring.Host{MemTotal: 64 << 30, Load1: 33}}, 8, "High CPU load"},
		{"no free memory", monitoring.Snapshot{Host: &monitoring.Host{MemTotal: 64 << 30, MemUsed: 60 << 30}}, 8, "Low available memory"},
		{"less memory than a sandbox needs", monitoring.Snapshot{Host: &monitoring.Host{MemTotal: 64 << 30, MemUsed: 52 << 30}}, 8, "Low available memory"},
		{"full disk", monitoring.Snapshot{Host: &monitoring.Host{MemTotal: 64 << 30, DiskTotal: 100, DiskUsed: 95}}, 8, "Low disk space"},
		{"tiny machine", monitoring.Snapshot{Host: &monitoring.Host{MemTotal: 512 << 20}}, 0, "Insufficient host memory"},
		{"Docker down", monitoring.Snapshot{Host: &monitoring.Host{MemTotal: 64 << 30}, DockerErr: true}, 0, "Waiting for Docker"},
		{"not sampled yet", monitoring.Snapshot{}, 0, "Waiting for host metrics"},
		{"old sample", monitoring.Snapshot{At: time.Now().Add(-26 * time.Second), Host: &monitoring.Host{MemTotal: 64 << 30}}, 0, "Waiting for host metrics"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.host.SetSnapshot(tc.snapshot)
			expect(t, taskhttp.TaskBoard{Mode: httpkit.TaskModeAuto, Capacity: tc.capacity, Hold: tc.hold})
		})
	}
}

func TestTaskEnqueueStoresTask(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	s := a.newSession(t)
	key := uuid.NewString()
	send := func(sessionID, prompt string) *harness.Response {
		t.Helper()
		return a.authed.WithIdempotencyKey(key).Post(t, tasksPath, taskhttp.TaskInput{SessionId: sessionID, Prompt: prompt})
	}

	resp := send(s.Id, "  add a test\n")
	task := harness.Decode[taskhttp.AgentTask](t, resp, http.StatusAccepted)
	resp.ExpectHeader(t, "Location", tasksPath+"/"+task.Id)
	want := taskhttp.AgentTask{
		Id: task.Id, SessionId: s.Id, SessionTitle: s.Title, ProjectName: a.project.Name, Harness: s.Harness,
		Prompt: "add a test", Status: taskhttp.AgentTaskStatusQueued, CreatedAt: task.CreatedAt, UpdatedAt: task.CreatedAt,
	}
	if task != want || time.Since(task.CreatedAt).Abs() > time.Minute {
		t.Fatalf("task = %+v, want %+v created now", task, want)
	}
	if got := a.get(t, task.Id); got != want {
		t.Fatalf("read task = %+v, want %+v", got, want)
	}
	if n := a.countTasks(t, `id = ? AND owner_id = ? AND session_id = ? AND request_id = ? AND prompt = 'add a test' AND status = 'queued'`,
		task.Id, a.owner.String(), s.Id, key); n != 1 {
		t.Fatalf("stored task rows = %d, want 1", n)
	}

	// A retry returns the same task, even after it was cancelled.
	a.authed.Post(t, tasksPath+"/"+task.Id+"/cancel", nil).ExpectStatus(t, http.StatusAccepted)
	retried := harness.Decode[taskhttp.AgentTask](t, send(s.Id, "add a test"), http.StatusAccepted)
	if retried.Id != task.Id || retried.Status != taskhttp.AgentTaskStatusCancelled {
		t.Fatalf("retried task = %+v, want cancelled task %s", retried, task.Id)
	}

	// The same key cannot name other work.
	other := a.newSession(t)
	send(s.Id, "another prompt").ExpectProblem(t, http.StatusConflict, "idempotency_conflict")
	send(other.Id, "add a test").ExpectProblem(t, http.StatusConflict, "idempotency_conflict")
	if n := a.countTasks(t, "true"); n != 1 {
		t.Fatalf("stored tasks = %d, want 1", n)
	}

	// The prompt limit counts characters, not bytes.
	long := strings.Repeat("é", 4000)
	if got := a.enqueue(t, s.Id, long); got.Prompt != long {
		t.Fatalf("long prompt was stored with %d bytes, want %d", len(got.Prompt), len(long))
	}
}

func TestTaskEnqueueValidation(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	s := a.newSession(t)
	valid := map[string]any{"session_id": s.Id, "prompt": "hello"}
	key := strings.Repeat("k", 8)

	for _, tc := range []struct {
		name   string
		key    string
		body   any
		fields map[string]string
	}{
		{"no prompt", key, map[string]any{"session_id": s.Id}, map[string]string{"prompt": "required"}},
		{"blank prompt", key, map[string]any{"session_id": s.Id, "prompt": " \n"}, map[string]string{"prompt": "required"}},
		{"long prompt", key, map[string]any{"session_id": s.Id, "prompt": strings.Repeat("p", 4001)}, map[string]string{"prompt": "max"}},
		{"no session", key, map[string]any{"prompt": "hello"}, map[string]string{"session_id": "invalid"}},
		{"malformed session", key, map[string]any{"session_id": "K3V9X1M7Q2AB", "prompt": "hello"}, map[string]string{"session_id": "invalid"}},
		{"no key", "", valid, map[string]string{"Idempotency-Key": "invalid"}},
		{"short key", key[1:], valid, map[string]string{"Idempotency-Key": "invalid"}},
		{"long key", strings.Repeat("k", 81), valid, map[string]string{"Idempotency-Key": "invalid"}},
		{"everything wrong", "", map[string]any{}, map[string]string{
			"prompt": "required", "session_id": "invalid", "Idempotency-Key": "invalid",
		}},
		{"unknown field", key, map[string]any{"session_id": s.Id, "prompt": "hello", "mode": "one"}, map[string]string{"body": "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := a.authed
			if tc.key != "" {
				client = client.WithIdempotencyKey(tc.key)
			}
			client.Post(t, tasksPath, tc.body).ExpectInvalid(t, tc.fields)
		})
	}
	a.authed.WithIdempotencyKey(key).Post(t, tasksPath, map[string]any{"session_id": s.Id, "prompt": strings.Repeat("p", 32<<10)}).
		ExpectProblem(t, http.StatusRequestEntityTooLarge, "body_too_large")
	a.post(t, nanoid.New(), "hello").ExpectProblem(t, http.StatusNotFound, "not_found")
	if n := a.countTasks(t, "true"); n != 0 {
		t.Fatalf("rejected requests stored %d tasks", n)
	}
}

func TestTaskEnqueueNeedsUsableSession(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)

	foreign := a.newSession(t)
	if err := a.DB.WithContext(t.Context()).Exec(`UPDATE project_sessions SET owner_id = ? WHERE id = ?`,
		a.SeedOtherUser(t).String(), foreign.Id).Error; err != nil {
		t.Fatalf("give session to another user: %v", err)
	}
	a.post(t, foreign.Id, "hello").ExpectProblem(t, http.StatusNotFound, "not_found")

	a.Runner.SetEnsureError(errors.New("no container"))
	failed := a.newSession(t)
	a.Runner.SetEnsureError(nil)
	a.post(t, failed.Id, "hello").ExpectProblem(t, http.StatusServiceUnavailable, "session_not_ready")

	// A session keeps accepting tasks while it runs a turn, but not without a model.
	s := a.newSession(t)
	started, release := a.holdTurns()
	a.sendTurn(t, s.Id, "manual").ExpectStatus(t, http.StatusAccepted)
	expectStarted(t, started, "manual")
	a.enqueue(t, s.Id, "while busy")
	close(release)
	a.WaitSessionIdle(t, s.Id)
	a.authed.Delete(t, "/api/v1/profiles/"+*s.ProfileId).ExpectStatus(t, http.StatusNoContent)
	a.post(t, s.Id, "hello").ExpectProblem(t, http.StatusConflict, "profile_required")

	if n := a.countTasks(t, "true"); n != 1 {
		t.Fatalf("stored tasks = %d, want only the accepted one", n)
	}
}

func TestTaskListFiltersAndPages(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	first, second := a.newSession(t), a.newSession(t)
	expect := func(query string, want ...string) string {
		t.Helper()
		got, next := a.list(t, query)
		if !slices.Equal(got, want) {
			t.Fatalf("tasks?%s = %q, want %q", query, got, want)
		}
		return next
	}
	expect("")
	for i, s := range []sessionhttp.Session{first, second, first, second, first} {
		a.seed(t, s.Id, fmt.Sprint(i+1))
	}
	cancelled := a.seed(t, second.Id, "6")
	a.authed.Post(t, tasksPath+"/"+cancelled.ID+"/cancel", nil).ExpectStatus(t, http.StatusAccepted)

	if next := expect("", "6", "5", "4", "3", "2", "1"); next != "" {
		t.Fatalf("next cursor = %q on the only page", next)
	}
	expect("session_id="+first.Id, "5", "3", "1")
	expect("status=cancelled", "6")
	expect("status=done")
	expect("session_id=" + nanoid.New())

	// Pages stay stable while new tasks arrive, and keep their filters.
	filter := "status=queued&limit=2&session_id=" + first.Id
	next := expect(filter, "5", "3")
	a.seed(t, first.Id, "7")
	if next = expect(filter+"&cursor="+next, "1"); next != "" {
		t.Fatalf("next cursor = %q on the last page", next)
	}
	next = expect("limit=6", "7", "6", "5", "4", "3", "2")
	expect("limit=6&cursor="+next, "1")

	for query, fields := range map[string]map[string]string{
		"limit=0":                   {"limit": "invalid"},
		"limit=101":                 {"limit": "invalid"},
		"status=paused":             {"status": "invalid"},
		"session_id=nope":           {"session_id": "invalid"},
		"owner=me":                  {"owner": "unknown"},
		"status=queued&status=done": {"status": "invalid"},
	} {
		a.authed.Get(t, tasksPath+"?"+query).ExpectInvalid(t, fields)
	}
	for _, cursor := range []string{"!", "x", "MA", base64.RawURLEncoding.EncodeToString([]byte("-1"))} {
		a.authed.Get(t, tasksPath+"?cursor="+url.QueryEscape(cursor)).ExpectProblem(t, http.StatusBadRequest, "invalid_cursor")
	}
}

func TestTasksBelongToOneAccount(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	task := a.seed(t, a.newSession(t).Id, "private")
	other := a.SeedOtherUser(t)
	for _, table := range []string{"agent_tasks", "project_sessions"} {
		if err := a.DB.WithContext(t.Context()).Exec(`UPDATE `+table+` SET owner_id = ?`, other.String()).Error; err != nil {
			t.Fatalf("give %s to another user: %v", table, err)
		}
	}

	for _, id := range []string{task.ID, nanoid.New(), "not-an-id"} {
		a.authed.Get(t, tasksPath+"/"+id).ExpectProblem(t, http.StatusNotFound, "not_found")
		a.authed.Post(t, tasksPath+"/"+id+"/cancel", nil).ExpectProblem(t, http.StatusNotFound, "not_found")
	}
	if got, _ := a.list(t, ""); len(got) != 0 {
		t.Fatalf("list shows another account's tasks: %q", got)
	}
	if got := a.storedStatus(t, task.ID); got != "queued" {
		t.Fatalf("another account's task = %s, want queued", got)
	}
}

func TestTaskEndpointsRequireAuth(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.BootstrapOwner(t, harness.DefaultOwner())
	path := tasksPath + "/" + nanoid.New()
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, tasksPath},
		{http.MethodPost, tasksPath},
		{http.MethodGet, tasksPath + "/queue"},
		{http.MethodGet, path},
		{http.MethodPost, path + "/cancel"},
	} {
		app.Client().Do(t, r.method, r.path, nil).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	}
}

func TestTaskStorageFailures(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	s := a.newSession(t)
	task := a.seed(t, s.Id, "hello")
	a.BreakTable(t, "agent_tasks")
	for _, resp := range []*harness.Response{
		a.authed.Get(t, tasksPath),
		a.authed.Get(t, tasksPath+"/queue"),
		a.authed.Get(t, tasksPath+"/"+task.ID),
		a.authed.Post(t, tasksPath+"/"+task.ID+"/cancel", nil),
		a.post(t, s.Id, "hello"),
	} {
		resp.ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	}
}

func TestTasksRunToCompletionInOrder(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModeAuto)
	s := a.newSession(t)
	started, release := a.holdTurns()
	first, second := a.enqueue(t, s.Id, "first"), a.enqueue(t, s.Id, "second")

	expectStarted(t, started, "first")
	if got := a.get(t, first.Id); got.Status != taskhttp.AgentTaskStatusRunning || !got.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("running task = %+v", got)
	}
	if got, _ := a.list(t, "status=running"); !slices.Equal(got, []string{"first"}) {
		t.Fatalf("running tasks = %q, want first", got)
	}
	// The task holds the session like any other turn.
	a.sendTurn(t, s.Id, "manual").ExpectProblem(t, http.StatusConflict, "session_busy")
	if got := a.storedStatus(t, second.Id); got != "queued" {
		t.Fatalf("second task = %s while the first one runs, want queued", got)
	}

	release <- struct{}{}
	ended := a.WaitEvent(t, s.Id, session.EventTurnEnded, 0)
	// Whoever sees the end of the turn also sees the task's outcome, because one
	// write stores both.
	if got := a.get(t, first.Id); got.Status != taskhttp.AgentTaskStatusDone || got.Detail != "" || !got.UpdatedAt.Equal(ended.Time) {
		t.Fatalf("finished task = %+v, want done at %s", got, ended.Time)
	}
	expectStarted(t, started, "second")
	release <- struct{}{}
	a.WaitTask(t, a.owner, second.Id, "done")
	a.expectPrompts(t, s.Id, "first", "second")

	// Cancelling finished work changes nothing.
	cancelled := harness.Decode[taskhttp.AgentTask](t, a.authed.Post(t, tasksPath+"/"+first.Id+"/cancel", nil), http.StatusAccepted)
	if cancelled.Status != taskhttp.AgentTaskStatusDone || !cancelled.UpdatedAt.Equal(ended.Time) {
		t.Fatalf("finished task after cancel = %+v, want it unchanged", cancelled)
	}
}

func TestTaskCancelledInQueueNeverRuns(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	s := a.newSession(t)
	doomed, next := a.enqueue(t, s.Id, "doomed"), a.enqueue(t, s.Id, "next")

	path := tasksPath + "/" + doomed.Id
	// A second cancel is harmless.
	for range 2 {
		resp := a.authed.Post(t, path+"/cancel", nil)
		got := harness.Decode[taskhttp.AgentTask](t, resp, http.StatusAccepted)
		resp.ExpectHeader(t, "Location", path)
		if got.Id != doomed.Id || got.Status != taskhttp.AgentTaskStatusCancelled || !got.UpdatedAt.After(doomed.UpdatedAt) {
			t.Fatalf("cancelled task = %+v", got)
		}
	}
	if got := a.storedStatus(t, next.Id); got != "queued" {
		t.Fatalf("other task = %s, want queued", got)
	}

	// The queue starts the oldest task first, so it passed over the cancelled one.
	a.setMode(t, httpkit.TaskModeAuto)
	a.WaitTask(t, a.owner, next.Id, "done")
	a.expectPrompts(t, s.Id, "next")
	if got := a.storedStatus(t, doomed.Id); got != "cancelled" {
		t.Fatalf("cancelled task = %s after the queue ran", got)
	}
}

func TestTaskApprovalAndCancelWhileRunning(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModeAuto)
	s := a.newSession(t)
	answers := make(chan string, 2)
	a.Runner.SetTurn(func(turn *harness.Turn) error {
		answer, err := turn.AskPermission("perm-1", protocol.ToolCall{Title: "Run tests", Kind: "execute"},
			protocol.PermissionOption{ID: "allow_once", Name: "Allow once", Kind: "allow_once"})
		answers <- answer
		if answer == "" && err == nil {
			turn.End("cancelled")
		}
		return err
	})
	approved, cancelled := a.enqueue(t, s.Id, "approved"), a.enqueue(t, s.Id, "cancelled")
	request := a.WaitEvent(t, s.Id, session.EventPermissionRequested, 0)
	if got := a.get(t, approved.Id); got.Status != taskhttp.AgentTaskStatusApproval {
		t.Fatalf("waiting task = %s, want approval", got.Status)
	}
	// A task that waits for its owner is listed as approval, not as running.
	for status, want := range map[string][]string{"approval": {"approved"}, "running": {}, "queued": {"cancelled"}} {
		if got, _ := a.list(t, "status="+status); !slices.Equal(got, want) {
			t.Fatalf("%s tasks = %q, want %q", status, got, want)
		}
	}
	a.authed.Patch(t, "/api/v1/sessions/"+s.Id+"/permissions/"+request.ItemID, sessionhttp.ReplyPermissionInput{OptionId: "allow_once"}).
		ExpectStatus(t, http.StatusNoContent)
	if got := harness.Receive(t, "the answer", answers); got != "allow_once" {
		t.Fatalf("answer = %q, want allow_once", got)
	}
	a.WaitTask(t, a.owner, approved.Id, "done")

	request = a.WaitEvent(t, s.Id, session.EventPermissionRequested, request.Seq)
	// A late cancel of the finished task must not stop the one running now.
	a.authed.Post(t, tasksPath+"/"+approved.Id+"/cancel", nil).ExpectStatus(t, http.StatusAccepted)
	if got := a.get(t, cancelled.Id); got.Status != taskhttp.AgentTaskStatusApproval {
		t.Fatalf("running task = %s after cancelling another one", got.Status)
	}
	a.authed.Post(t, tasksPath+"/"+cancelled.Id+"/cancel", nil).ExpectStatus(t, http.StatusAccepted)
	if got := harness.Receive(t, "the cancel", answers); got != "" {
		t.Fatalf("cancelled turn got answer %q", got)
	}
	a.WaitTask(t, a.owner, cancelled.Id, "cancelled")
	if got := a.WaitEvent(t, s.Id, session.EventTurnEnded, request.Seq); got.StopReason != "cancelled" {
		t.Fatalf("turn ended with %q, want cancelled", got.StopReason)
	}
	if got := len(a.Runner.Commands(s.Id, protocol.CommandCancel)); got != 1 {
		t.Fatalf("host received %d cancels, want 1", got)
	}
	if got := a.storedStatus(t, approved.Id); got != "done" {
		t.Fatalf("finished task = %s, want done", got)
	}
}

func TestTaskFailuresDoNotStopTheQueue(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModeAuto)
	s := a.newSession(t)
	a.Runner.SetTurn(func(turn *harness.Turn) error {
		switch turn.Prompt.Text {
		case "refuse":
			turn.Fail(strings.Repeat("é", 600))
		case "crash":
			return errors.New("out of memory")
		}
		return nil
	})
	refused, crashed, fine := a.enqueue(t, s.Id, "refuse"), a.enqueue(t, s.Id, "crash"), a.enqueue(t, s.Id, "work")
	a.WaitTask(t, a.owner, refused.Id, "failed")
	a.WaitTask(t, a.owner, crashed.Id, "failed")
	a.WaitTask(t, a.owner, fine.Id, "done")

	// The detail is the turn's error, cut to 500 characters.
	want := "The turn failed: "
	want += strings.Repeat("é", 500-len(want))
	if got := a.get(t, refused.Id); got.Detail != want {
		t.Fatalf("refused task = %+v, want detail %q", got, want)
	}
	if got := a.get(t, crashed.Id).Detail; got != "The harness stopped: out of memory" {
		t.Fatalf("crashed task detail = %q", got)
	}
	if got := a.get(t, fine.Id).Detail; got != "" {
		t.Fatalf("finished task detail = %q, want none", got)
	}
	a.expectPrompts(t, s.Id, "refuse", "crash", "work")
}

func TestTaskFailsWhenSessionCannotRunIt(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	profiles, err := a.LLM.ListProfiles(t.Context(), a.owner)
	if err != nil {
		t.Fatalf("list profiles: %v", err)
	}
	removed := seedSecondProfile(t, a.App, a.owner, profiles[0])
	noModel := a.CreateSession(t, a.authed, sessionhttp.CreateSessionInput{ProjectId: a.project.Id, ProfileId: &removed.ID})
	broken, healthy := a.newSession(t), a.newSession(t)
	tasks := map[string]session.Task{
		"Choose a model in the session.": a.seed(t, noModel.Id, "no model"),
		"Session is not ready.":          a.seed(t, broken.Id, "broken"),
	}
	last := a.seed(t, healthy.Id, "healthy")

	// Both sessions stop being usable after their tasks were accepted.
	a.authed.Delete(t, "/api/v1/profiles/"+removed.ID).ExpectStatus(t, http.StatusNoContent)
	a.authed.Delete(t, "/api/v1/sessions/"+broken.Id+"/runtime").ExpectStatus(t, http.StatusNoContent)
	a.Runner.SetEnsureError(errors.New("no container"))
	a.authed.Put(t, "/api/v1/sessions/"+broken.Id+"/runtime", nil).ExpectStatus(t, http.StatusAccepted)
	a.WaitSessionSettled(t, broken.Id)
	a.Runner.SetEnsureError(nil)

	a.setMode(t, httpkit.TaskModeAuto)
	for detail, task := range tasks {
		if got := a.WaitTask(t, a.owner, task.ID, "failed"); got.Detail != detail {
			t.Fatalf("task %q failed with %q, want %q", task.Prompt, got.Detail, detail)
		}
		a.expectPrompts(t, task.SessionID)
	}
	a.WaitTask(t, a.owner, last.ID, "done")
}

func TestTaskFailsWhenItsTurnCannotBeStored(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModeAuto)
	s := a.newSession(t)
	a.FailInserts(t, "session_events")
	task := a.seed(t, s.Id, "hello")
	// The queue had already claimed the task, so it must not stay running.
	got := a.WaitTask(t, a.owner, task.ID, "failed")
	if got.Detail != "Could not start the task. Check the session before retrying." {
		t.Fatalf("task detail = %q", got.Detail)
	}
	if a.Sessions.Running(s.Id) {
		t.Fatal("session still runs the failed task")
	}
	a.expectPrompts(t, s.Id)
}

func TestTaskModeLimitsParallelTasks(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	first, second := a.newSession(t), a.newSession(t)
	started, release := a.holdTurns()
	a.seed(t, first.Id, "first")
	waiting := a.seed(t, second.Id, "second")
	idle := func(s sessionhttp.Session) {
		t.Helper()
		a.host.WaitDispatch(t)
		if a.Sessions.Running(s.Id) || len(a.prompts(s.Id)) != 0 {
			t.Fatalf("the queue started work in session %s", s.Id)
		}
	}

	idle(first)
	a.setMode(t, httpkit.TaskModeOne)
	expectStarted(t, started, "first")
	idle(second)
	if got, want := a.queue(t), (taskhttp.TaskBoard{Mode: httpkit.TaskModeOne, Capacity: 1, Hold: "At capacity"}); got != want {
		t.Fatalf("queue = %+v, want %+v", got, want)
	}

	// A higher limit lets the second task join the first one.
	a.setMode(t, httpkit.TaskModeTwo)
	expectStarted(t, started, "second")
	if !a.Sessions.Running(first.Id) {
		t.Fatal("first task ended before it was released")
	}
	close(release)
	a.WaitTask(t, a.owner, waiting.ID, "done")
}

func TestTaskStartsOnlyOnFreshMetrics(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	first, second := a.newSession(t), a.newSession(t)
	started, waiting := a.seed(t, first.Id, "first"), a.seed(t, second.Id, "second")

	// This sample cannot show what the first task uses, so it admits only one.
	sample := monitoring.Snapshot{At: time.Now(), Host: &monitoring.Host{MemTotal: 64 << 30}}
	a.host.SetSnapshot(sample)
	a.setMode(t, httpkit.TaskModeAuto)
	a.WaitTask(t, a.owner, started.ID, "done")
	if got := a.queue(t).Hold; got != "Waiting for fresh metrics" {
		t.Fatalf("hold = %q, want fresh metrics", got)
	}
	if got := a.storedStatus(t, waiting.ID); got != "queued" {
		t.Fatalf("second task = %s on the same sample, want queued", got)
	}
	sample.At = time.Now()
	a.host.SetSnapshot(sample)
	a.WaitTask(t, a.owner, waiting.ID, "done")
}

func TestTaskWaitsForBusySessionWithoutBlockingOthers(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	busy, free := a.newSession(t), a.newSession(t)
	started, release := a.holdTurns()
	a.sendTurn(t, busy.Id, "manual").ExpectStatus(t, http.StatusAccepted)
	expectStarted(t, started, "manual")
	waiting := a.seed(t, busy.Id, "waiting")
	a.seed(t, free.Id, "free")
	a.setMode(t, httpkit.TaskModeAuto)

	// The older task is considered first, so the queue has passed over it by now.
	expectStarted(t, started, "free")
	if got := a.storedStatus(t, waiting.ID); got != "queued" {
		t.Fatalf("task of the busy session = %s, want queued", got)
	}
	close(release)
	expectStarted(t, started, "waiting")
	a.WaitTask(t, a.owner, waiting.ID, "done")
	a.expectPrompts(t, busy.Id, "manual", "waiting")
}

// A message that arrives after the queue found the session idle, but before it
// claimed the task, gets the session.
func TestTaskYieldsToTurnSentWhileItStarts(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	contested, other := a.newSession(t), a.newSession(t)
	started, release := a.holdTurns()
	waiting := a.seed(t, contested.Id, "waiting")
	a.seed(t, other.Id, "other")

	// Between those two steps the queue looks up the models of a new key. That is
	// where this test stops it. The second new key gives the message its own lookup.
	models, err := a.LLMValidator.ValidateAPIKey(t.Context(), "anthropic", "any")
	if err != nil {
		t.Fatalf("read fake models: %v", err)
	}
	rotateKey := func(key string) {
		t.Helper()
		if _, err := a.LLM.SaveAPIKey(t.Context(), a.owner, llm.APIKeyInput{
			ID: "anthropic-test", Name: "Anthropic Test", Provider: "anthropic", Key: key, Replace: true,
		}); err != nil {
			t.Fatalf("replace key: %v", err)
		}
	}
	rotateKey("sk-ant-second-key")
	starting, resume := make(chan struct{}), make(chan struct{})
	var lookups atomic.Int32
	a.LLMValidator.SetValidateFunc(func(context.Context, string, string) ([]string, error) {
		if lookups.Add(1) == 1 {
			close(starting)
			select {
			case <-resume:
			case <-t.Context().Done():
			}
		}
		return models, nil
	})
	a.setMode(t, httpkit.TaskModeAuto)
	harness.Receive(t, "the queue to start the task", starting)
	rotateKey("sk-ant-third-key")
	a.sendTurn(t, contested.Id, "manual").ExpectStatus(t, http.StatusAccepted)
	expectStarted(t, started, "manual")
	close(resume)

	// The same dispatch moves on to the next session.
	expectStarted(t, started, "other")
	if got := a.storedStatus(t, waiting.ID); got != "queued" {
		t.Fatalf("task = %s while the message has the session, want queued", got)
	}
	close(release)
	a.WaitTask(t, a.owner, waiting.ID, "done")
	a.WaitSessionIdle(t, contested.Id)
	a.expectPrompts(t, contested.Id, "manual", "waiting")
	a.expectSingleTurns(t, contested.Id)
}

func TestTaskStaysQueuedWhenPausedDuringClaim(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	s := a.newSession(t)
	task := a.seed(t, s.Id, "hello")

	// The queue reads the metrics when it starts looking for work, and again when
	// it claims a task. This test changes the mode at both points.
	read, resume := make(chan struct{}), make(chan struct{})
	a.host.OnRead(func() {
		select {
		case read <- struct{}{}:
		case <-t.Context().Done():
			return
		}
		select {
		case <-resume:
		case <-t.Context().Done():
		}
	})
	harness.Receive(t, "a dispatch of the task queue", read)
	a.setMode(t, httpkit.TaskModeAuto)
	resume <- struct{}{}
	harness.Receive(t, "the claim", read)
	a.setMode(t, httpkit.TaskModePaused)
	a.host.OnRead(nil)
	resume <- struct{}{}
	if a.Sessions.Running(s.Id) || a.storedStatus(t, task.ID) != "queued" {
		t.Fatal("the queue started a task after it was paused")
	}

	a.setMode(t, httpkit.TaskModeAuto)
	a.WaitTask(t, a.owner, task.ID, "done")
	a.expectPrompts(t, s.Id, "hello")
}

func TestTaskQueueLimit(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	s := a.newSession(t)
	oldest := a.seed(t, s.Id, "0")
	for i := range 98 {
		a.seed(t, s.Id, fmt.Sprint(i+1))
	}

	// Several requests compete for the last place.
	var requests []func() *harness.Response
	for range 5 {
		requests = append(requests, func() *harness.Response { return a.post(t, s.Id, "last place") })
	}
	accepted := 0
	for _, resp := range harness.Concurrently(t, requests...) {
		if resp.StatusCode == http.StatusAccepted {
			accepted++
			continue
		}
		resp.ExpectProblem(t, http.StatusConflict, "task_queue_full")
	}
	if n := a.countTasks(t, "status = 'queued'"); accepted != 1 || n != 100 {
		t.Fatalf("accepted %d tasks with %d queued, want 1 and 100", accepted, n)
	}

	// Only queued tasks count.
	a.authed.Post(t, tasksPath+"/"+oldest.ID+"/cancel", nil).ExpectStatus(t, http.StatusAccepted)
	a.enqueue(t, s.Id, "after cancel")
	a.post(t, s.Id, "one too many").ExpectProblem(t, http.StatusConflict, "task_queue_full")
}

func TestTaskConcurrentRetriesQueueOneTask(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	s := a.newSession(t)
	client := a.authed.WithIdempotencyKey(uuid.NewString())
	requests := slices.Repeat([]func() *harness.Response{func() *harness.Response {
		return client.Post(t, tasksPath, taskhttp.TaskInput{SessionId: s.Id, Prompt: "once"})
	}}, 8)
	ids := map[string]bool{}
	for _, resp := range harness.Concurrently(t, requests...) {
		ids[harness.Decode[taskhttp.AgentTask](t, resp, http.StatusAccepted).Id] = true
	}
	if n := a.countTasks(t, "true"); len(ids) != 1 || n != 1 {
		t.Fatalf("retries returned %d tasks and stored %d, want 1", len(ids), n)
	}
}

func TestDeletedSessionDropsItsTasks(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModeAuto)
	s := a.newSession(t)
	started, _ := a.holdTurns()
	running, queued := a.seed(t, s.Id, "running"), a.seed(t, s.Id, "queued")
	expectStarted(t, started, "running")
	a.authed.Delete(t, "/api/v1/sessions/"+s.Id).ExpectStatus(t, http.StatusNoContent)
	for _, task := range []session.Task{running, queued} {
		a.authed.Get(t, tasksPath+"/"+task.ID).ExpectProblem(t, http.StatusNotFound, "not_found")
	}
	if n := a.countTasks(t, "true"); n != 0 {
		t.Fatalf("stored tasks = %d, want none", n)
	}
	a.expectPrompts(t, s.Id, "running")
}

// expectSingleTurns checks that a session never ran two turns at once.
func (a taskApp) expectSingleTurns(t *testing.T, sessionID string) {
	t.Helper()
	transcript, err := a.Sessions.Transcript(t.Context(), sessionID)
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	running := false
	for _, e := range transcript.Events {
		if e.Type != session.EventTurnStarted && e.Type != session.EventTurnEnded {
			continue
		}
		if running == (e.Type == session.EventTurnStarted) {
			t.Fatalf("session %s has overlapping turns at event %d", sessionID, e.Seq)
		}
		running = !running
	}
	if running {
		t.Fatalf("session %s has a turn that never ended", sessionID)
	}
}

// onDispatch calls start when a dispatch begins, as often as rounds says. Each
// round delays the dispatch a little longer, so that its claims meet the requests
// of start at different points.
func (a taskApp) onDispatch(t *testing.T, rounds int, start func(round int)) {
	t.Helper()
	ticks := make(chan int)
	a.host.OnRead(func() {
		select {
		case round := <-ticks:
			for range round * 5 {
				_, _ = a.Sessions.List(t.Context(), "")
			}
		default: // Nobody waits: the last round still runs, or this is a claim.
		}
	})
	defer a.host.OnRead(nil)
	for round := range rounds {
		select {
		case ticks <- round:
		case <-time.After(harness.WaitTimeout):
			t.Fatal("timed out waiting for a dispatch of the task queue")
		}
		start(round)
	}
}

func TestTaskClaimsRaceManualTurns(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	// Turns of a round last until all its requests were answered, so that a
	// second turn in a session would overlap the first one.
	var gate atomic.Pointer[chan struct{}]
	a.Runner.SetTurn(func(turn *harness.Turn) error {
		select {
		case <-*gate.Load():
			return nil
		case <-turn.Context.Done():
			return turn.Context.Err()
		}
	})
	var sessions []string
	var tasks []session.Task
	for i := range 4 {
		s := a.newSession(t)
		sessions = append(sessions, s.Id)
		tasks = append(tasks, a.seed(t, s.Id, fmt.Sprint("task ", i)))
	}
	hold := func() chan struct{} {
		ch := make(chan struct{})
		gate.Store(&ch)
		return ch
	}
	release := hold()
	a.setMode(t, httpkit.TaskModeAuto)

	// Each dispatch tries the sessions in turn, while every one of them also gets
	// a message.
	want := map[string][]string{}
	a.onDispatch(t, 4, func(round int) {
		var requests []func() *harness.Response
		for _, id := range sessions {
			requests = append(requests, func() *harness.Response { return a.sendTurn(t, id, fmt.Sprint("manual ", round)) })
		}
		for i, resp := range harness.Concurrently(t, requests...) {
			if resp.StatusCode == http.StatusAccepted {
				want[sessions[i]] = append(want[sessions[i]], fmt.Sprint("manual ", round))
				continue
			}
			resp.ExpectProblem(t, http.StatusConflict, "session_busy")
		}
		close(release)
		for _, id := range sessions {
			a.WaitSessionIdle(t, id)
		}
		release = hold()
	})
	close(release)

	// No task is lost to a manual turn, and nothing runs twice.
	for i, id := range sessions {
		a.WaitTask(t, a.owner, tasks[i].ID, "done")
		a.WaitSessionIdle(t, id)
		a.expectSingleTurns(t, id)
		got := a.prompts(id)
		want[id] = append(want[id], tasks[i].Prompt)
		slices.Sort(got)
		slices.Sort(want[id])
		if !slices.Equal(got, want[id]) {
			t.Fatalf("session %s ran %q, want %q", id, got, want[id])
		}
	}
}

func TestTaskClaimsRaceCancellation(t *testing.T) {
	t.Parallel()

	a := newTaskApp(t, httpkit.TaskModePaused)
	a.Runner.SetTurn(func(turn *harness.Turn) error {
		if err := turn.WaitCancel(); err != nil {
			return err
		}
		turn.End("cancelled")
		return nil
	})
	sessions := []sessionhttp.Session{a.newSession(t), a.newSession(t), a.newSession(t)}
	var tasks []session.Task
	for range 2 {
		for _, s := range sessions {
			tasks = append(tasks, a.seed(t, s.Id, "work"))
		}
	}
	a.setMode(t, httpkit.TaskModeAuto)
	a.onDispatch(t, 2, func(round int) {
		var requests []func() *harness.Response
		first := round * len(sessions)
		for _, task := range tasks[first : first+len(sessions)] {
			requests = append(requests, func() *harness.Response {
				return a.authed.Post(t, tasksPath+"/"+task.ID+"/cancel", nil)
			})
		}
		for _, resp := range harness.Concurrently(t, requests...) {
			resp.ExpectStatus(t, http.StatusAccepted)
		}
	})

	// Whether the claim or the cancel came first, the task ends cancelled.
	for _, task := range tasks {
		a.WaitTask(t, a.owner, task.ID, "cancelled")
		a.WaitSessionIdle(t, task.SessionID)
		a.expectSingleTurns(t, task.SessionID)
	}
}

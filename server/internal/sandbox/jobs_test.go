package sandbox_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

// blockingRun records builds and holds each one until released or cancelled.
type blockingRun struct {
	mu       sync.Mutex
	started  chan string
	release  chan struct{}
	finished []string
}

func newBlockingRun() *blockingRun {
	return &blockingRun{started: make(chan string, 8), release: make(chan struct{})}
}

func (b *blockingRun) run(ctx context.Context, req sandbox.ProvisionRequest) (*sandbox.Sandbox, error) {
	b.started <- req.ProjectID
	var err error
	select {
	case <-b.release:
	case <-ctx.Done():
		err = ctx.Err()
	}
	b.mu.Lock()
	b.finished = append(b.finished, req.ProjectID)
	b.mu.Unlock()
	return nil, err
}

func waitFor(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case id := <-ch:
		return id
	case <-time.After(5 * time.Second):
		t.Fatal("build did not start")
		return ""
	}
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestJobsRunOneBuildAtATime(t *testing.T) {
	b := newBlockingRun()
	var failures []string
	var mu sync.Mutex
	jobs := sandbox.NewJobs(t.Context(), b.run, func(req sandbox.ProvisionRequest, err error) {
		mu.Lock()
		failures = append(failures, req.ProjectID)
		mu.Unlock()
	})
	t.Cleanup(jobs.Stop)

	for _, id := range []string{"a", "b", "c"} {
		if err := jobs.Enqueue(sandbox.ProvisionRequest{ProjectID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if got := waitFor(t, b.started); got != "a" {
		t.Fatalf("first build = %q", got)
	}
	if err := jobs.Enqueue(sandbox.ProvisionRequest{ProjectID: "a"}); !errors.Is(err, sandbox.ErrBuildPending) {
		t.Fatalf("duplicate running build error = %v", err)
	}
	if err := jobs.Enqueue(sandbox.ProvisionRequest{ProjectID: "c"}); !errors.Is(err, sandbox.ErrBuildPending) {
		t.Fatalf("duplicate queued build error = %v", err)
	}
	if s := jobs.State("a"); !s.Running || s.Queued {
		t.Fatalf("running state = %+v", s)
	}
	if s := jobs.State("c"); !s.Queued || s.Position != 2 {
		t.Fatalf("queued state = %+v", s)
	}

	// Cancelling a queued build drops it without running it.
	if !jobs.Cancel("b") || jobs.State("b").Queued {
		t.Fatal("queued build was not cancelled")
	}
	if s := jobs.State("c"); s.Position != 1 {
		t.Fatalf("position after cancel = %+v", s)
	}
	// Cancelling the running build stops it and records the failure.
	if !jobs.Cancel("a") {
		t.Fatal("running build was not cancelled")
	}
	if got := waitFor(t, b.started); got != "c" {
		t.Fatalf("next build = %q", got)
	}
	if s := jobs.State("a"); s.Running || s.Error != context.Canceled.Error() {
		t.Fatalf("cancelled build state = %+v", s)
	}
	b.release <- struct{}{}
	eventually(t, func() bool { return !jobs.State("c").Running })
	if s := jobs.State("c"); s.Error != "" {
		t.Fatalf("successful build state = %+v", s)
	}
	if jobs.Cancel("missing") {
		t.Fatal("cancelled a build that does not exist")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(failures) != 1 || failures[0] != "a" {
		t.Fatalf("failures = %v", failures)
	}
	// Enqueueing again clears the previous error.
	if err := jobs.Enqueue(sandbox.ProvisionRequest{ProjectID: "a"}); err != nil || jobs.State("a").Error != "" {
		t.Fatalf("requeue = %v, %+v", err, jobs.State("a"))
	}
}

func TestJobsStopCancelsRunningBuild(t *testing.T) {
	b := newBlockingRun()
	jobs := sandbox.NewJobs(context.Background(), b.run, nil)
	if err := jobs.Enqueue(sandbox.ProvisionRequest{ProjectID: "a"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b.started)
	jobs.Stop()
	b.mu.Lock()
	finished := len(b.finished)
	b.mu.Unlock()
	if finished != 1 {
		t.Fatal("Stop returned before the running build finished")
	}
	if err := jobs.Enqueue(sandbox.ProvisionRequest{ProjectID: "b"}); !errors.Is(err, sandbox.ErrJobsStopped) {
		t.Fatalf("enqueue after stop = %v", err)
	}
}

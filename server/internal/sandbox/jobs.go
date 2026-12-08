package sandbox

import (
	"context"
	"errors"
	"slices"
	"sync"
)

var (
	ErrBuildPending = errors.New("a build for this project is already queued or running")
	ErrJobsStopped  = errors.New("the build queue has stopped")
)

// JobState reports a project's build in this server process.
type JobState struct {
	Queued bool
	// Position counts from 1 among queued builds.
	Position int
	Running  bool
	// Error is the last failure of a build that ended in this process.
	Error string
}

// Jobs runs provisioning builds in the background, one at a time, because
// Provision holds a build slot per data directory. Queued builds are lost on
// restart; the dashboard offers to start them again.
type Jobs struct {
	run     func(context.Context, ProvisionRequest) (*Sandbox, error)
	onError func(ProvisionRequest, error)
	ctx     context.Context
	stop    context.CancelFunc
	wake    chan struct{}
	done    chan struct{}

	mu     sync.Mutex
	queue  []ProvisionRequest
	active *ProvisionRequest
	cancel context.CancelFunc
	errors map[string]string
}

// NewJobs starts the worker. Builds stop when ctx ends or Stop is called.
// onError, when set, observes failed builds.
func NewJobs(ctx context.Context, run func(context.Context, ProvisionRequest) (*Sandbox, error), onError func(ProvisionRequest, error)) *Jobs {
	ctx, stop := context.WithCancel(ctx)
	j := &Jobs{run: run, onError: onError, ctx: ctx, stop: stop, wake: make(chan struct{}, 1), done: make(chan struct{}), errors: map[string]string{}}
	go j.work()
	return j
}

// Enqueue adds a build unless one is already queued or running for the project.
func (j *Jobs) Enqueue(req ProvisionRequest) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.ctx.Err() != nil {
		return ErrJobsStopped
	}
	if j.pending(req.ProjectID) {
		return ErrBuildPending
	}
	j.queue = append(j.queue, req)
	delete(j.errors, req.ProjectID)
	select {
	case j.wake <- struct{}{}:
	default:
	}
	return nil
}

func (j *Jobs) pending(projectID string) bool {
	return (j.active != nil && j.active.ProjectID == projectID) ||
		slices.ContainsFunc(j.queue, func(r ProvisionRequest) bool { return r.ProjectID == projectID })
}

// Cancel removes a queued build or stops a running one. It reports whether
// there was a build to cancel.
func (j *Jobs) Cancel(projectID string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.active != nil && j.active.ProjectID == projectID {
		j.cancel()
		return true
	}
	before := len(j.queue)
	j.queue = slices.DeleteFunc(j.queue, func(r ProvisionRequest) bool { return r.ProjectID == projectID })
	return len(j.queue) != before
}

func (j *Jobs) State(projectID string) JobState {
	j.mu.Lock()
	defer j.mu.Unlock()
	state := JobState{Error: j.errors[projectID]}
	if j.active != nil && j.active.ProjectID == projectID {
		state.Running = true
	}
	if i := slices.IndexFunc(j.queue, func(r ProvisionRequest) bool { return r.ProjectID == projectID }); i >= 0 {
		state.Queued, state.Position = true, i+1
	}
	return state
}

// Stop cancels the running build, drops queued builds and waits for the
// worker to finish cleaning up.
func (j *Jobs) Stop() {
	j.stop()
	<-j.done
}

func (j *Jobs) work() {
	defer close(j.done)
	for {
		j.mu.Lock()
		for len(j.queue) == 0 {
			j.mu.Unlock()
			select {
			case <-j.wake:
			case <-j.ctx.Done():
				return
			}
			j.mu.Lock()
		}
		req := j.queue[0]
		j.queue = j.queue[1:]
		ctx, cancel := context.WithCancel(j.ctx)
		j.active, j.cancel = &req, cancel
		j.mu.Unlock()

		_, err := j.run(ctx, req)
		cancel()

		j.mu.Lock()
		j.active, j.cancel = nil, nil
		if err != nil {
			j.errors[req.ProjectID] = err.Error()
		}
		j.mu.Unlock()
		if err != nil && j.onError != nil {
			j.onError(req, err)
		}
	}
}

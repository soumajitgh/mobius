package opencode

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/soumajitgh/mobius/server/runner/agent"
	"github.com/soumajitgh/mobius/server/runner/agent/acp"
	"github.com/soumajitgh/mobius/server/runner/process"
)

const Path = "/opt/mobius/bin/opencode"

type Config struct {
	Path, WorkDir, Home             string
	ModelBaseURL, ModelID, ModelKey string
	MaxFrameBytes                   int
}

func Factory(supervisor *process.Supervisor, cfg Config) agent.Factory {
	return func(ctx context.Context, publish func(agent.Update)) (agent.Adapter, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if cfg.ModelBaseURL == "" || cfg.ModelID == "" || cfg.ModelKey == "" {
			return nil, agent.ErrUnavailable
		}
		p, err := supervisor.Start(process.ProcessSpec{
			Executable: cfg.Path, WorkingDir: cfg.WorkDir, Args: []string{"acp"},
			Env: []string{
				"HOME=" + cfg.Home, "XDG_DATA_HOME=" + cfg.Home + "/.local/share",
				"XDG_CACHE_HOME=/run/mobius/cache", "XDG_CONFIG_HOME=/run/mobius/config",
				"PATH=/opt/mobius/bin:/usr/local/bin:/usr/bin:/bin",
				"OPENCODE_MODEL_BASE_URL=" + cfg.ModelBaseURL,
				"OPENCODE_MODEL_ID=" + cfg.ModelID,
				"OPENCODE_MODEL_API_KEY=" + cfg.ModelKey,
				"OPENCODE_DISABLE_PROJECT_CONFIG=1",
				"OPENCODE_DISABLE_AUTOUPDATE=1",
			},
		})
		if err != nil {
			return nil, agent.ErrUnavailable
		}
		child := &adapter{Client: acp.New(p.Stdin(), p.Stdout(), cfg.WorkDir, "mobius/coder", cfg.MaxFrameBytes, publish),
			process: p, supervisor: supervisor, done: make(chan struct{})}
		go func() { _, _ = io.Copy(io.Discard, p.Stderr()) }()
		go func() {
			select {
			case <-p.Done():
			case <-child.Client.Done():
			}
			close(child.done)
		}()
		return child, nil
	}
}

type adapter struct {
	*acp.Client
	process      *process.Process
	supervisor   *process.Supervisor
	done         chan struct{}
	closeStreams sync.Once
	ioErr        error
}

func (a *adapter) Done() <-chan struct{} { return a.done }

func (a *adapter) Shutdown(ctx context.Context) error {
	a.closeStreams.Do(func() {
		// EOF allows opencode acp to exit on its own. Closing the output pipe
		// also releases a connection stalled on an invalid frame.
		a.ioErr = a.process.CloseIO()
	})
	return errors.Join(a.ioErr, a.supervisor.StopProcess(ctx, a.process))
}

package runner

import (
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/soumajitgh/mobius/server/runner/agent"
	"github.com/soumajitgh/mobius/server/runner/agent/opencode"
	"github.com/soumajitgh/mobius/server/runner/event"
)

type agentSettings struct {
	Lifecycle  agent.Config
	OpenCode   opencode.Config
	SpoolDir   string
	SpoolBytes int64
}

func loadAgentSettings(value func(string, string) string) (agentSettings, error) {
	cfg := agentSettings{
		OpenCode: opencode.Config{
			Path:    value("MOBIUS_OPENCODE_PATH", opencode.Path),
			WorkDir: "/workspace", Home: "/home/mobius",
			ModelBaseURL: value(opencode.ModelBaseURLEnv, ""),
			ModelID:      value(opencode.ModelIDEnv, ""),
			ModelKey:     value(opencode.ModelKeyEnv, ""),
		},
		SpoolDir: value("MOBIUS_RUNNER_EVENT_DIR", "/home/mobius/.mobius/events"),
	}
	for _, setting := range []struct {
		name, fallback string
		target         *time.Duration
	}{
		{"MOBIUS_AGENT_INIT_TIMEOUT", "30s", &cfg.Lifecycle.InitTimeout},
		{"MOBIUS_AGENT_SESSION_TIMEOUT", "30s", &cfg.Lifecycle.SessionTimeout},
		{"MOBIUS_AGENT_CANCEL_TIMEOUT", "10s", &cfg.Lifecycle.CancelTimeout},
		{"MOBIUS_MAX_TURN_DURATION", "60m", &cfg.Lifecycle.TurnTimeout},
	} {
		d, err := time.ParseDuration(value(setting.name, setting.fallback))
		if err != nil || d <= 0 || d > 24*time.Hour {
			return agentSettings{}, fmt.Errorf("%s must be a positive duration of at most 24h", setting.name)
		}
		*setting.target = d
	}
	frame, err := strconv.ParseUint(value("MOBIUS_ACP_MAX_MESSAGE_BYTES", strconv.Itoa(4<<20)), 10, 32)
	if err != nil || frame < 1024 || frame > 8<<20 {
		return agentSettings{}, fmt.Errorf("MOBIUS_ACP_MAX_MESSAGE_BYTES must be between 1024 and 8388608")
	}
	cfg.OpenCode.MaxFrameBytes = int(frame)
	spool, err := strconv.ParseUint(value("MOBIUS_RUNNER_EVENT_SPOOL_BYTES", strconv.Itoa(event.DefaultSpoolBytes)), 10, 32)
	if err != nil || spool < 128<<10 || spool > 256<<20 {
		return agentSettings{}, fmt.Errorf("MOBIUS_RUNNER_EVENT_SPOOL_BYTES must be between 128 KiB and 256 MiB")
	}
	cfg.SpoolBytes = int64(spool)
	if !filepath.IsAbs(cfg.OpenCode.Path) || !filepath.IsAbs(cfg.SpoolDir) {
		return agentSettings{}, fmt.Errorf("MOBIUS_OPENCODE_PATH and MOBIUS_RUNNER_EVENT_DIR must be absolute")
	}
	if err := cfg.OpenCode.ValidateModel(false); err != nil {
		return agentSettings{}, err
	}
	return cfg, nil
}

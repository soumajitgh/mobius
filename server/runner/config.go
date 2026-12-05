package runner

import (
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"time"

	"github.com/soumajitgh/mobius/server/runner/protocol"
)

const (
	DefaultShutdownTimeout = 10 * time.Second
	defaultProcessStop     = 5 * time.Second
	defaultProcessKill     = 2 * time.Second
	processStopTimeoutEnv  = "MOBIUS_RUNNER_PROCESS_STOP_TIMEOUT"
	processKillTimeoutEnv  = "MOBIUS_RUNNER_PROCESS_KILL_TIMEOUT"
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

type Config struct {
	Port               uint16
	SandboxID          string
	Generation         int64
	CheckStorage       bool
	ShutdownTimeout    time.Duration
	ProcessStopTimeout time.Duration
	ProcessKillTimeout time.Duration
	LogLevel           slog.Level
	token              string
	agent              agentSettings
}

// LoadConfig validates the Runner environment without including values in errors.
func LoadConfig(lookup func(string) (string, bool)) (Config, error) {
	value := func(key, fallback string) string {
		if raw, ok := lookup(key); ok {
			return raw
		}
		return fallback
	}
	port, err := strconv.ParseUint(value("MOBIUS_RUNNER_PORT", strconv.Itoa(protocol.DefaultPort)), 10, 16)
	if err != nil || port == 0 {
		return Config{}, fmt.Errorf("MOBIUS_RUNNER_PORT must be a port from 1 to 65535")
	}
	token := value("MOBIUS_RUNNER_TOKEN", "")
	if !protocol.ValidToken(token) {
		return Config{}, fmt.Errorf("MOBIUS_RUNNER_TOKEN must be a nonempty URL-safe bearer token")
	}
	id := value("MOBIUS_SANDBOX_ID", "")
	if !identifier.MatchString(id) {
		return Config{}, fmt.Errorf("MOBIUS_SANDBOX_ID must be a valid sandbox identifier")
	}
	generation, err := strconv.ParseUint(value("MOBIUS_SANDBOX_GENERATION", ""), 10, 63)
	if err != nil || generation == 0 {
		return Config{}, fmt.Errorf("MOBIUS_SANDBOX_GENERATION must be a positive integer")
	}
	checkStorage, err := strconv.ParseBool(value(protocol.ManagedStorageEnv, "false"))
	if err != nil {
		return Config{}, fmt.Errorf("%s must be a boolean", protocol.ManagedStorageEnv)
	}
	shutdown, err := time.ParseDuration(value("MOBIUS_RUNNER_SHUTDOWN_TIMEOUT", DefaultShutdownTimeout.String()))
	if err != nil || shutdown <= 0 {
		return Config{}, fmt.Errorf("MOBIUS_RUNNER_SHUTDOWN_TIMEOUT must be a positive duration")
	}
	stopTimeout, killTimeout, err := processTimeouts(lookup, shutdown)
	if err != nil {
		return Config{}, err
	}
	agentConfig, err := loadAgentSettings(value)
	if err != nil {
		return Config{}, err
	}
	var logLevel slog.Level
	switch value("MOBIUS_LOG_LEVEL", "info") {
	case "debug":
		logLevel = slog.LevelDebug
	case "info":
		logLevel = slog.LevelInfo
	case "warn":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		return Config{}, fmt.Errorf("MOBIUS_LOG_LEVEL must be debug, info, warn or error")
	}
	return Config{
		Port: uint16(port), SandboxID: id, Generation: int64(generation),
		CheckStorage:    checkStorage,
		ShutdownTimeout: shutdown, ProcessStopTimeout: stopTimeout, ProcessKillTimeout: killTimeout,
		LogLevel: logLevel, token: token, agent: agentConfig,
	}, nil
}

func processTimeouts(lookup func(string) (string, bool), shutdown time.Duration) (time.Duration, time.Duration, error) {
	stop, kill := defaultProcessStop, defaultProcessKill
	explicit := make(map[string]bool, 2)
	for _, setting := range []struct {
		key string
		out *time.Duration
	}{{processStopTimeoutEnv, &stop}, {processKillTimeoutEnv, &kill}} {
		if raw, ok := lookup(setting.key); ok {
			duration, err := time.ParseDuration(raw)
			if err != nil || duration <= 0 {
				return 0, 0, fmt.Errorf("%s must be a positive duration", setting.key)
			}
			*setting.out = duration
			explicit[setting.key] = true
		}
	}
	// Keep time for Runner finalization when Docker supplies a shorter budget.
	budget := shutdown - max(shutdown/10, time.Nanosecond)
	switch {
	case !explicit[processStopTimeoutEnv] && !explicit[processKillTimeoutEnv]:
		if budget < defaultProcessStop+defaultProcessKill {
			stop = budget * 5 / 7
			kill = budget - stop
		}
	case !explicit[processStopTimeoutEnv]:
		stop = min(stop, budget-kill)
	case !explicit[processKillTimeoutEnv]:
		kill = min(kill, budget-stop)
	}
	if stop <= 0 || kill <= 0 || stop > budget-kill {
		return 0, 0, fmt.Errorf("%s and %s must fit within 90%% of MOBIUS_RUNNER_SHUTDOWN_TIMEOUT", processStopTimeoutEnv, processKillTimeoutEnv)
	}
	return stop, kill, nil
}

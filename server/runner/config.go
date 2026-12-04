package runner

import (
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"time"

	"github.com/soumajitgh/mobius/server/runner/protocol"
)

const DefaultShutdownTimeout = 10 * time.Second

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

type Config struct {
	Port            uint16
	SandboxID       string
	Generation      int64
	ShutdownTimeout time.Duration
	LogLevel        slog.Level
	token           string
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
	shutdown, err := time.ParseDuration(value("MOBIUS_RUNNER_SHUTDOWN_TIMEOUT", DefaultShutdownTimeout.String()))
	if err != nil || shutdown <= 0 {
		return Config{}, fmt.Errorf("MOBIUS_RUNNER_SHUTDOWN_TIMEOUT must be a positive duration")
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
		ShutdownTimeout: shutdown, LogLevel: logLevel, token: token,
	}, nil
}

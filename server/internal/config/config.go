package config

import (
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"strconv"

	"github.com/soumajitgh/mobius/server/internal/event"
)

type Config struct {
	Host           string
	Port           int
	LogLevel       slog.Level
	EventRetention int
}

var hostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$`)
var decimal = regexp.MustCompile(`^[0-9]+$`)

func Load(lookup func(string) (string, bool)) (Config, error) {
	value := func(key, fallback string) string {
		if v, ok := lookup(key); ok {
			return v
		}
		return fallback
	}

	cfg := Config{Host: value("HOST", "127.0.0.1")}
	if net.ParseIP(cfg.Host) == nil && !hostname.MatchString(cfg.Host) {
		return Config{}, fmt.Errorf("HOST must be a hostname or an unbracketed IP address")
	}

	port := value("PORT", "8080")
	number, err := strconv.Atoi(port)
	if err != nil || !decimal.MatchString(port) || number < 1 || number > 65535 {
		return Config{}, fmt.Errorf("PORT must be an integer between 1 and 65535")
	}
	cfg.Port = number

	retention := value("EVENT_RETENTION", "256")
	cfg.EventRetention, err = strconv.Atoi(retention)
	if err != nil || !decimal.MatchString(retention) || cfg.EventRetention < 1 || cfg.EventRetention > event.MaxRetention {
		return Config{}, fmt.Errorf("EVENT_RETENTION must be an integer between 1 and %d", event.MaxRetention)
	}

	switch value("LOG_LEVEL", "info") {
	case "debug":
		cfg.LogLevel = slog.LevelDebug
	case "info":
		cfg.LogLevel = slog.LevelInfo
	case "warn":
		cfg.LogLevel = slog.LevelWarn
	case "error":
		cfg.LogLevel = slog.LevelError
	default:
		return Config{}, fmt.Errorf("LOG_LEVEL must be debug, info, warn, or error")
	}

	return cfg, nil
}

func (c Config) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

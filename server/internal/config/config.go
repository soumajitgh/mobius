package config

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/soumajitgh/mobius/server/internal/event"
	"go.uber.org/zap/zapcore"
)

type Config struct {
	Secret         []byte
	Production     bool
	Proxy          netip.Prefix
	Host           string
	Port           int
	LogLevel       zapcore.Level
	EventRetention int
	DataDir        string
}

var hostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$`)
var decimal = regexp.MustCompile(`^[0-9]+$`)

func Load(lookup func(string) (string, bool)) (Config, error) {
	value := withDefaults(lookup)

	cfg := Config{Host: value("HOST", "127.0.0.1")}
	if net.ParseIP(cfg.Host) == nil && !hostname.MatchString(cfg.Host) {
		return Config{}, fmt.Errorf("HOST must be a hostname or an unbracketed IP address")
	}

	port, valid := parsePort(value("PORT", "8080"))
	if !valid {
		return Config{}, fmt.Errorf("PORT must be an integer between 1 and 65535")
	}
	cfg.Port = port

	retention := value("EVENT_RETENTION", "256")
	count, err := strconv.Atoi(retention)
	if err != nil || !decimal.MatchString(retention) || count < 1 || count > event.MaxRetention {
		return Config{}, fmt.Errorf("EVENT_RETENTION must be an integer between 1 and %d", event.MaxRetention)
	}
	cfg.EventRetention = count

	switch value("LOG_LEVEL", "info") {
	case "debug":
		cfg.LogLevel = zapcore.DebugLevel
	case "info":
		cfg.LogLevel = zapcore.InfoLevel
	case "warn":
		cfg.LogLevel = zapcore.WarnLevel
	case "error":
		cfg.LogLevel = zapcore.ErrorLevel
	default:
		return Config{}, fmt.Errorf("LOG_LEVEL must be debug, info, warn, or error")
	}

	raw := value("MOBIUS_SECRET_TOKEN", "")
	cfg.Secret, err = base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil || len(cfg.Secret) < 32 || base64.StdEncoding.EncodeToString(cfg.Secret) != raw {
		return Config{}, fmt.Errorf("MOBIUS_SECRET_TOKEN requires base64 encoding of at least 32 random bytes")
	}
	cfg.Production = value("APP_ENV", "production") != "development"
	if proxy := value("MOBIUS_TRUSTED_PROXY", ""); proxy != "" {
		cfg.Proxy, err = netip.ParsePrefix(proxy)
		if err != nil {
			return Config{}, fmt.Errorf("invalid MOBIUS_TRUSTED_PROXY")
		}
	}
	cfg.DataDir, err = LoadDataDir(lookup)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

func parsePort(value string) (int, bool) {
	port, err := strconv.Atoi(value)
	return port, err == nil && decimal.MatchString(value) && port >= 1 && port <= 65535
}

func LoadDataDir(lookup func(string) (string, bool)) (string, error) {
	for _, key := range []string{"DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD", "DB_SSLMODE"} {
		if value, _ := lookup(key); value != "" {
			return "", fmt.Errorf("legacy PostgreSQL setting %s is set: follow the SQLite cutover in infra/README.md before removing the old settings", key)
		}
	}
	if path, explicit := lookup("MOBIUS_DATA_DIR"); explicit {
		if !filepath.IsAbs(path) {
			return "", fmt.Errorf("MOBIUS_DATA_DIR must be an absolute path, got %q", path)
		}
		return filepath.Clean(path), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("set MOBIUS_DATA_DIR: resolve home directory: %w", err)
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("set MOBIUS_DATA_DIR: home directory %q is not absolute", home)
	}
	return filepath.Join(home, ".mobius"), nil
}

func withDefaults(lookup func(string) (string, bool)) func(string, string) string {
	return func(key, fallback string) string {
		if v, ok := lookup(key); ok {
			return v
		}
		return fallback
	}
}

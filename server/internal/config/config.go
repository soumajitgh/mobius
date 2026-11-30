package config

import (
	"fmt"
	"net"
	"regexp"
	"strconv"

	"github.com/soumajitgh/mobius/server/internal/event"
	"go.uber.org/zap/zapcore"
)

type Config struct {
	Host           string
	Port           int
	LogLevel       zapcore.Level
	EventRetention int
	Database       *Database
}

type Database struct {
	Host     string
	Port     int
	Name     string
	User     string
	Password string
	SSLMode  string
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

	cfg.Database, err = loadDatabase(value)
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

func loadDatabase(value func(string, string) string) (*Database, error) {
	host := value("DB_HOST", "")
	if host == "" {
		return nil, nil
	}
	if net.ParseIP(host) == nil && !hostname.MatchString(host) {
		return nil, fmt.Errorf("DB_HOST must be a hostname or an unbracketed IP address")
	}
	port, valid := parsePort(value("DB_PORT", "5432"))
	if !valid {
		return nil, fmt.Errorf("DB_PORT must be an integer between 1 and 65535")
	}
	cfg := Database{
		Host:     host,
		Port:     port,
		Name:     value("DB_NAME", "mobius"),
		User:     value("DB_USER", "mobius"),
		Password: value("DB_PASSWORD", ""),
		SSLMode:  value("DB_SSLMODE", "verify-full"),
	}
	if cfg.Name == "" || cfg.User == "" {
		return nil, fmt.Errorf("DB_NAME and DB_USER must be nonempty")
	}
	switch cfg.SSLMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
		return &cfg, nil
	default:
		return nil, fmt.Errorf("DB_SSLMODE must be disable, allow, prefer, require, verify-ca, or verify-full")
	}
}

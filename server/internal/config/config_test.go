package config

import (
	"log/slog"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	for _, test := range []struct {
		name, address, invalid string
		env                    map[string]string
		level                  slog.Level
	}{
		{name: "defaults", address: "0.0.0.0:8080", level: slog.LevelInfo},
		{name: "overrides", address: "[::1]:9090", env: map[string]string{"HOST": "::1", "PORT": "9090", "LOG_LEVEL": "debug"}, level: slog.LevelDebug},
		{name: "host with port", invalid: "HOST", env: map[string]string{"HOST": "localhost:80"}},
		{name: "blank host", invalid: "HOST", env: map[string]string{"HOST": ""}},
		{name: "zero port", invalid: "PORT", env: map[string]string{"PORT": "0"}},
		{name: "overflow port", invalid: "PORT", env: map[string]string{"PORT": "65536"}},
		{name: "nondecimal port", invalid: "PORT", env: map[string]string{"PORT": "+80"}},
		{name: "log level", invalid: "LOG_LEVEL", env: map[string]string{"LOG_LEVEL": "trace"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := Load(func(key string) (string, bool) {
				v, ok := test.env[key]
				return v, ok
			})
			if test.invalid != "" {
				if err == nil || !strings.Contains(err.Error(), test.invalid) {
					t.Fatalf("expected error for %s, got %v", test.invalid, err)
				}
				return
			}
			if err != nil || cfg.Address() != test.address || cfg.LogLevel != test.level {
				t.Fatalf("got %+v, %v", cfg, err)
			}
		})
	}
}

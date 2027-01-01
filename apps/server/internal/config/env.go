package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/joho/godotenv"
)

// LoadDotEnv loads environment variables from one .env file when present: the
// repository root .env when running from apps/server/, or .env in the working
// directory anywhere else. Existing process environment variables are never
// overwritten.
func LoadDotEnv() error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}
	path := dotEnvPath(wd)
	// godotenv.Load leaves variables that are already set unchanged.
	if err := godotenv.Load(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load %s: %w", path, err)
	}
	return nil
}

func dotEnvPath(wd string) string {
	wd = filepath.Clean(wd)
	apps := filepath.Dir(wd)
	if filepath.Base(wd) == "server" && filepath.Base(apps) == "apps" && isRegularFile(filepath.Join(wd, "go.mod")) {
		return filepath.Join(filepath.Dir(apps), ".env")
	}
	return filepath.Join(wd, ".env")
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

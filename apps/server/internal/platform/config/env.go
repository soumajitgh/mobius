package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/joho/godotenv"
)

// LoadDotEnv loads environment variables from .env in the working directory
// when present, falling back to the repository root .env when running from
// apps/server/ (or server/). Existing process environment variables are never
// overwritten.
func LoadDotEnv() error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}
	return loadDotEnv(dotEnvCandidates(wd), os.LookupEnv, os.Setenv)
}

func dotEnvCandidates(wd string) []string {
	wd = filepath.Clean(wd)
	paths := []string{filepath.Join(wd, ".env")}
	if filepath.Base(wd) == "server" && isRegularFile(filepath.Join(wd, "go.mod")) {
		parent := filepath.Dir(wd)
		if filepath.Base(parent) == "apps" {
			paths = append(paths, filepath.Join(filepath.Dir(parent), ".env"))
		} else {
			paths = append(paths, filepath.Join(parent, ".env"))
		}
	}
	return paths
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func loadDotEnv(paths []string, lookup func(string) (string, bool), setenv func(string, string) error) error {
	values := make(map[string]string)
	var keys []string

	for _, path := range paths {
		parsed, err := godotenv.Read(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("load %s: %w", path, err)
		}
		for key, value := range parsed {
			if _, exists := lookup(key); exists {
				continue
			}
			current, seen := values[key]
			if !seen {
				keys = append(keys, key)
				values[key] = value
				continue
			}
			// Let fallback files (such as root .env) populate keys left empty in server/.env.
			if current == "" && value != "" {
				values[key] = value
			}
		}
	}

	sort.Strings(keys)
	for _, key := range keys {
		if err := setenv(key, values[key]); err != nil {
			return fmt.Errorf("set %s from .env: %w", key, err)
		}
	}
	return nil
}

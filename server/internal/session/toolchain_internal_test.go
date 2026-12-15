package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPinsToolchain(t *testing.T) {
	for _, name := range append([]string{".config/mise/conf.d/java.toml"}, toolchainFiles...) {
		dir := t.TempDir()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if !pinsToolchain(dir) {
			t.Errorf("%s pins no toolchain", name)
		}
	}
	dir := t.TempDir()
	for _, name := range []string{".nvmrc", ".python-version", "sub/mise.toml", ".config/mise/conf.d/notes.txt"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, ".tool-versions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if pinsToolchain(dir) {
		t.Error("files mise does not read pinned a toolchain")
	}
}

func TestProjectLocks(t *testing.T) {
	var locks projectLocks
	unlock, err := locks.lock(t.Context(), "project-a")
	if err != nil {
		t.Fatal(err)
	}
	// Another project does not wait.
	other, err := locks.lock(t.Context(), "project-b")
	if err != nil {
		t.Fatal(err)
	}
	other()

	// The same project waits until the holder unlocks, or its context ends.
	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := locks.lock(short, "project-a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second lock while held = %v", err)
	}
	acquired := make(chan func())
	go func() {
		next, err := locks.lock(t.Context(), "project-a")
		if err != nil {
			t.Error(err)
		}
		acquired <- next
	}()
	select {
	case <-acquired:
		t.Fatal("second lock acquired while held")
	case <-time.After(20 * time.Millisecond):
	}
	unlock()
	select {
	case next := <-acquired:
		next()
	case <-time.After(time.Second):
		t.Fatal("second lock not acquired after unlock")
	}
}

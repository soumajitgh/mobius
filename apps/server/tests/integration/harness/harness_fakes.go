package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	harnessmod "github.com/soumajitgh/mobius/apps/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// SetReleases publishes the versions of a harness kind, newest first.
func (s *FakeHarnessSource) SetReleases(t *testing.T, kind string, releases ...harnessmod.Release) {
	t.Helper()
	catalog, err := harnessmod.Catalog()
	if err != nil {
		t.Fatalf("read harness catalogue: %v", err)
	}
	entry, ok := catalog[kind]
	if !ok {
		t.Fatalf("harness %q is not in the catalogue", kind)
	}
	key := entry.Source.Package
	if key == "" {
		key = entry.Source.Repository
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releases[key] = slices.Clone(releases)
}

// SetError makes listing versions fail, or work again if err is nil.
func (s *FakeHarnessSource) SetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// SetBundled replaces the harness versions in the sandbox image.
func (s *FakeHarnessSandbox) SetBundled(versions map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bundled = maps.Clone(versions)
}

// HarnessDownload is what an install container was asked to download.
type HarnessDownload struct {
	// Path is where session containers see the version.
	Path string
	// Source is the npm package with its version, or the archive's URL.
	Source string
	// Pin is the archive's checksum, or the newest publication time that npm
	// dependencies may have.
	Pin string
}

// HarnessInstalls plays the containers that install harness versions. By default
// every download and every check succeeds.
type HarnessInstalls struct {
	mu        sync.Mutex
	startErr  error
	download  func(ctx context.Context, d HarnessDownload) error
	check     RunnerScript
	downloads []HarnessDownload
	checks    []protocol.StartRequest
}

// RunHarnessUpdates starts the worker that installs harness versions, as the
// server does at startup, and returns the fake containers it installs them in.
func (a *App) RunHarnessUpdates(t *testing.T) *HarnessInstalls {
	t.Helper()
	installs := &HarnessInstalls{}
	a.HarnessSandbox.mu.Lock()
	a.HarnessSandbox.runFn = installs.run
	bundled := maps.Clone(a.HarnessSandbox.bundled)
	a.HarnessSandbox.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.Harnesses.Run(ctx)
	}()
	// This runs before the cleanup of New closes the database.
	t.Cleanup(func() {
		cancel()
		<-done
	})
	Eventually(t, "the bundled harness versions", func() bool {
		for kind, status := range a.Harnesses.Statuses() {
			if status.Version != bundled[kind] {
				return false
			}
		}
		return true
	})
	return installs
}

// SetStartError makes install containers fail to start.
func (i *HarnessInstalls) SetStartError(err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.startErr = err
}

// SetDownload runs download before each version is written. Its error fails the
// download, and its text is the installer's output.
func (i *HarnessInstalls) SetDownload(download func(ctx context.Context, d HarnessDownload) error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.download = download
}

// SetCheck plays the runner that checks a downloaded version, or reports every
// version ready if nil.
func (i *HarnessInstalls) SetCheck(check RunnerScript) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.check = check
}

// Downloads returns the downloads so far.
func (i *HarnessInstalls) Downloads() []HarnessDownload {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.downloads)
}

// Checks returns the start requests that checked a version so far.
func (i *HarnessInstalls) Checks() []protocol.StartRequest {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.checks)
}

// run plays one container with dir mounted at /workspace.
func (i *HarnessInstalls) run(_ context.Context, dir string, use func(harnessmod.Exec, string) error) error {
	i.mu.Lock()
	startErr := i.startErr
	i.mu.Unlock()
	if startErr != nil {
		return startErr
	}
	return use(func(ctx context.Context, argv []string, stdin io.Reader, stdout io.Writer) (int, error) {
		if slices.Contains(argv, protocol.HarnessCheckCommand) {
			return i.runCheck(ctx, stdin, stdout)
		}
		return i.runDownload(ctx, dir, argv, stdout)
	}, "/workspace")
}

func (i *HarnessInstalls) runCheck(ctx context.Context, stdin io.Reader, stdout io.Writer) (int, error) {
	var req protocol.StartRequest
	if err := json.NewDecoder(stdin).Decode(&req); err != nil {
		return 1, err
	}
	i.mu.Lock()
	i.checks = append(i.checks, req)
	check := i.check
	i.mu.Unlock()
	out := json.NewEncoder(stdout)
	if check != nil {
		return check(ctx, req, out)
	}
	return 0, out.Encode(protocol.Event{Type: protocol.EventReady})
}

// runDownload answers "sh -c <script> install <target> <path> <source> <pin>".
func (i *HarnessInstalls) runDownload(ctx context.Context, dir string, argv []string, stdout io.Writer) (int, error) {
	if len(argv) != 8 || argv[4] != "/workspace/package" {
		return 1, fmt.Errorf("unexpected install command %q", argv)
	}
	d := HarnessDownload{Path: argv[5], Source: argv[6], Pin: argv[7]}
	i.mu.Lock()
	i.downloads = append(i.downloads, d)
	download := i.download
	i.mu.Unlock()

	// A failed download can leave files behind, so write them in any case.
	bin := filepath.Join(dir, "package", "bin")
	err := errors.Join(os.MkdirAll(bin, 0o755), os.WriteFile(filepath.Join(bin, "source"), []byte(d.Source), 0o600))
	if err != nil {
		return 1, err
	}
	if download != nil {
		if err := download(ctx, d); err != nil {
			_, _ = io.WriteString(stdout, err.Error())
			return 1, ctx.Err()
		}
	}
	return 0, nil
}

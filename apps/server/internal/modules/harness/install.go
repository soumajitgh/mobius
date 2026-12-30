package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

const (
	installTimeout = 10 * time.Minute
	checkTimeout   = 2 * time.Minute
	stagingDir     = ".staging"
	// runtimeID is the sandbox user when the server itself runs as root.
	runtimeID = 10001
	// maxOutput bounds the installer output kept for the error message.
	maxOutput = 2000
)

// npmScript installs an npm package without running any package's scripts.
// The dependencies must be as old as the package itself has to be.
const npmScript = `set -eu
umask 022
export HOME=/tmp
mkdir -p "$1/bin"
/opt/mobius/node/bin/node /opt/mobius/node/lib/node_modules/npm/bin/npm-cli.js install --prefix "$1" \
  --cache /tmp/npm --ignore-scripts --omit=dev --no-audit --no-fund --no-update-notifier ${4:+"--before=$4"} "$3"
wrap() {
  test -e "$1/node_modules/.bin/$4"
  printf '#!/bin/sh\nexec /opt/mobius/node/bin/node %s/node_modules/.bin/%s "$@"\n' "$2" "$4" > "$1/bin/$3"
  chmod 0755 "$1/bin/$3"
}
`

// archiveScript downloads a release archive and unpacks it after verifying it.
const archiveScript = `set -eu
umask 022
mkdir -p "$1/bin"
curl -fsSL --retry 3 --retry-all-errors --proto '=https' -o /tmp/harness.tar.gz "$3"
echo "$4  /tmp/harness.tar.gz" | sha256sum -c -
`

// programs puts the commands Mobius runs in a version's bin directory. $1 is
// the directory being installed and $2 its final path in session containers.
var programs = map[string]string{
	protocol.HarnessOpenCode: `tar -xzf /tmp/harness.tar.gz --no-same-owner -C "$1/bin" opencode
chmod 0755 "$1/bin/opencode"
`,
	protocol.HarnessAntigravity: `tar -xzf /tmp/harness.tar.gz --no-same-owner -C "$1/bin" antigravity
chmod 0755 "$1/bin/antigravity"
`,
	protocol.HarnessCodex: `wrap "$1" "$2" codex-acp codex-acp
wrap "$1" "$2" codex codex
`,
	protocol.HarnessClaude: `wrap "$1" "$2" claude-acp claude-agent-acp
cd "$1/bin"
for cli in ../node_modules/@anthropic-ai/claude-agent-sdk-linux-*/claude; do
  case "$cli" in *-musl/*) continue ;; esac
  test -x "$cli"
  ln -sf "$cli" claude
done
test -x claude
`,
}

// Exec runs argv in an install container.
type Exec = func(ctx context.Context, argv []string, stdin io.Reader, stdout io.Writer) (exitCode int, err error)

// Sandbox runs installs in containers of the sandbox image.
type Sandbox interface {
	// RunHarness starts a short-lived container that can write only to dir,
	// mounted at target, calls use, and removes the container.
	RunHarness(ctx context.Context, dir string, use func(exec Exec, target string) error) error
	// BaseHarnesses returns the image's architecture and bundled versions.
	BaseHarnesses(ctx context.Context) (arch string, bundled map[string]string, err error)
}

// checkError reports a version that installed but does not work.
type checkError struct{ reason string }

func (e checkError) Error() string { return "the check failed: " + e.reason }

// install downloads a release, checks it with request and leaves it in the
// harness's version directory. The container that downloads it gets no
// credentials and cannot write to any other version. A version that is still
// installed may be running, so it is checked again but never replaced.
func (s *Service) install(ctx context.Context, kind string, release Release, before time.Time, request protocol.StartRequest) error {
	staging, err := s.stage(kind)
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	final := s.dir(kind, release.Version)
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	present := s.installed(kind, release.Version)
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	err = s.sandbox.RunHarness(ctx, staging, func(exec Exec, target string) error {
		if present {
			return check(ctx, exec, request)
		}
		script, args := npmScript, []string{s.catalog[kind].Source.Package + "@" + release.Version, ""}
		if release.URL != "" {
			script, args = archiveScript, []string{release.URL, release.SHA256}
		} else if !before.IsZero() {
			args[1] = before.UTC().Format(time.RFC3339)
		}
		argv := append([]string{
			"sh", "-c", "exec 2>&1\n" + script + programs[kind], "install",
			path.Join(target, "package"), path.Join(protocol.HarnessRoot, kind, release.Version),
		}, args...)
		var output tail
		code, err := exec(ctx, argv, nil, &output)
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("the download failed: %s", output.String())
		}
		// The container sees the version at its final path once it moves there.
		if err := os.Rename(filepath.Join(staging, "package"), final); err != nil {
			return err
		}
		return check(ctx, exec, request)
	})
	if err != nil && !present {
		return errors.Join(err, os.RemoveAll(final))
	}
	return err
}

// check starts the installed version and opens a session with it.
func check(ctx context.Context, exec Exec, request protocol.StartRequest) error {
	line, err := json.Marshal(request)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	var output bytes.Buffer
	if _, err := exec(ctx, []string{"/mobius-runner", protocol.HarnessCheckCommand}, bytes.NewReader(append(line, '\n')), &output); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return checkError{"it did not start in time"}
		}
		return err
	}
	var event protocol.Event
	if err := json.Unmarshal(output.Bytes(), &event); err != nil {
		return errors.New("the check did not report a result")
	}
	if event.Type != protocol.EventReady {
		return checkError{event.Error}
	}
	return nil
}

// stage creates an empty directory the sandbox user can write to.
func (s *Service) stage(kind string) (string, error) {
	dir, err := os.MkdirTemp(filepath.Join(s.root, stagingDir), kind+"-")
	if err != nil {
		return "", err
	}
	return dir, own(dir)
}

// own lets the sandbox user write to dir and everyone read it.
func own(dir string) error {
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		return os.Chown(dir, runtimeID, runtimeID)
	}
	return nil
}

// tail keeps the end of a command's output.
type tail struct{ buf []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*maxOutput {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-maxOutput:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	out := t.buf[max(0, len(t.buf)-maxOutput):]
	return strings.TrimSpace(strings.ToValidUTF8(string(out), ""))
}

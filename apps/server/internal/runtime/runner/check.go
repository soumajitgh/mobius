package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/proc"
)

// harnessCheckTimeout bounds a harness check after the harness initialized.
const harnessCheckTimeout = 30 * time.Second

// HarnessCheck reads a StartRequest line, starts that harness version in a
// temporary home and opens a session the way a session host does. It sends no
// prompt and selects no model, so the request's key need not be valid.
func HarnessCheck(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	proc.AdoptOrphans()
	defer proc.ReapDescendants()
	out := &emitter{enc: json.NewEncoder(stdout)}
	agent, err := checkHarness(ctx, stdin)
	if err != nil {
		out.emit(protocol.Event{Type: protocol.EventError, Error: err.Error()})
		return err
	}
	out.emit(protocol.Event{Type: protocol.EventReady, Harness: agent})
	return nil
}

func checkHarness(ctx context.Context, stdin io.Reader) (string, error) {
	var req protocol.StartRequest
	if err := readRequest(bufio.NewReaderSize(stdin, 64<<10), &req); err != nil {
		return "", err
	}
	adapter, err := harness.For(req.Harness)
	if err != nil {
		return "", err
	}
	state, err := os.MkdirTemp("", "mobius-harness-check-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(state)
	paths := sessionPaths{ID: "check", Workspace: filepath.Join(state, "workspace"), State: state}
	scratch := filepath.Join(state, "scratch")
	for _, dir := range []string{paths.home(), paths.Workspace, scratch} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return "", err
		}
	}
	argv, env, err := adapter.Launch(req, paths.home(), scratch)
	if err != nil {
		return "", err
	}
	process, err := startACP(ctx, argv, paths.Workspace, env, harnessHooks{}.handler())
	if err != nil {
		return "", err
	}
	defer process.stop()
	if req.HarnessVersion != "" && !strings.HasSuffix(process.agent, " "+req.HarnessVersion) {
		return "", fmt.Errorf("expected version %s, but the harness reports %q", req.HarnessVersion, process.agent)
	}
	ctx, cancel := context.WithTimeout(ctx, harnessCheckTimeout)
	defer cancel()
	setup, err := harness.SessionFor(adapter, req)
	if err != nil {
		return "", err
	}
	if err := authenticate(ctx, process.conn, setup); err != nil {
		return "", err
	}
	session, _, err := openHarnessSession(ctx, process.conn, paths, []any{}, setup.Meta, false)
	if err != nil {
		return "", err
	}
	if req.Agent != "" {
		if err := setOption(ctx, process.conn, session, "mode", req.Agent); err != nil {
			return "", err
		}
	}
	return process.agent, nil
}

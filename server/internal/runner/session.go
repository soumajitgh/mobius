package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	acp "github.com/coder/acp-go-sdk"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"golang.org/x/sys/unix"
)

const defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// sessionPaths locates a session's files inside the runtime container.
type sessionPaths struct {
	ID, Worktree, State string
}

func pathsFor(id string) (sessionPaths, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed == uuid.Nil || parsed.String() != id {
		return sessionPaths{}, errors.New("session ID must be a canonical UUID")
	}
	return sessionPaths{
		ID:       id,
		Worktree: protocol.WorkspaceRoot,
		State:    protocol.SessionStatePath,
	}, nil
}

func (p sessionPaths) home() string      { return filepath.Join(p.State, "home") }
func (p sessionPaths) harnessID() string { return filepath.Join(p.State, "harness-session") }

// harnessHooks receive what the harness sends during its session: updates
// gets session/update notifications, and permission answers
// session/request_permission. A nil permission refuses every request.
type harnessHooks struct {
	updates    func(json.RawMessage)
	permission func(context.Context, json.RawMessage) any
}

// harness is a session's harness process with its harness session open and
// the requested model and agent selected.
type harness struct {
	process *acpProcess
	session string
	ready   protocol.Event
	close   func()
}

// openHarness locks the session for the harness's lifetime, creates its worktree, starts the harness and
// opens or resumes the harness session. updates receives the session/update
// notifications of that harness session; updates the harness replays while
// loading the session arrive before openHarness returns.
func openHarness(ctx context.Context, req protocol.StartRequest, hooks harnessHooks) (_ *harness, err error) {
	paths, err := pathsFor(req.Session)
	if err != nil {
		return nil, err
	}
	if req.Model == "" || len(req.Config) == 0 {
		return nil, errors.New("start request needs a model and a harness configuration")
	}
	if err := os.MkdirAll(paths.home(), 0o700); err != nil {
		return nil, fmt.Errorf("prepare session state: %w", err)
	}
	var cleanup []func()
	closeAll := func() {
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}
	defer func() {
		if err != nil {
			closeAll()
		}
	}()
	unlock, err := lockSession(paths)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, unlock)

	adapter, err := harnessFor(req.Harness)
	if err != nil {
		return nil, err
	}
	// The configuration and the key live only in container-local storage.
	scratch, err := os.MkdirTemp("", "mobius-session-")
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, func() { os.RemoveAll(scratch) })
	argv, env, err := adapter.launch(req, paths, scratch)
	if err != nil {
		return nil, err
	}
	handler := func(reqCtx context.Context, method string, params json.RawMessage) (any, *acp.RequestError) {
		switch method {
		case acp.ClientMethodSessionUpdate:
			hooks.updates(params)
			return nil, nil
		case acp.ClientMethodSessionRequestPermission:
			if hooks.permission == nil {
				return refusePermission(params), nil
			}
			return hooks.permission(reqCtx, params), nil
		}
		return nil, acp.NewMethodNotFound(method)
	}
	process, err := startACP(ctx, argv, paths.Worktree, env, handler)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, process.stop)

	harnessSession, resumed, err := openHarnessSession(ctx, process.conn, paths)
	if err != nil {
		return nil, err
	}
	// A resumed session does not keep its model; select it every time.
	if err := selectModel(ctx, process.conn, harnessSession, req.Model); err != nil {
		return nil, err
	}
	if req.Agent != "" {
		if err := setOption(ctx, process.conn, harnessSession, "mode", req.Agent); err != nil {
			return nil, err
		}
	}
	return &harness{
		process: process, session: harnessSession, close: closeAll,
		ready: protocol.Event{
			Type: protocol.EventReady, Worktree: paths.Worktree, Branch: protocol.Branch(paths.ID),
			Harness: process.agent, HarnessSession: harnessSession, Resumed: resumed,
		},
	}, nil
}

var errTooLarge = errors.New("request is too large")

// readRequest decodes the first line of input into req.
func readRequest(input *bufio.Reader, req any) error {
	var line []byte
	for {
		chunk, more, err := input.ReadLine()
		if err != nil {
			return fmt.Errorf("read request: %w", err)
		}
		line = append(line, chunk...)
		if len(line) > protocol.MaxRequestBytes {
			return errTooLarge
		}
		if !more {
			break
		}
	}
	if err := json.Unmarshal(line, req); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}
	return nil
}

// lockSession keeps two commands from sharing one harness state directory.
func lockSession(paths sessionPaths) (func(), error) {
	f, err := os.OpenFile(filepath.Join(paths.State, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.New("another turn is running in this session")
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

// openHarnessSession resumes the session's harness conversation, or starts a
// new one when there is none or it cannot be loaded.
func openHarnessSession(ctx context.Context, conn *acp.Connection, paths sessionPaths) (string, bool, error) {
	if saved, err := os.ReadFile(paths.harnessID()); err == nil && len(saved) > 0 {
		id := strings.TrimSpace(string(saved))
		_, err := acp.SendRequest[json.RawMessage](conn, ctx, acp.AgentMethodSessionLoad, map[string]any{
			"sessionId": id, "cwd": paths.Worktree, "mcpServers": []any{},
		})
		if err == nil {
			return id, true, nil
		}
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	created, err := acp.SendRequest[struct {
		SessionID string `json:"sessionId"`
	}](conn, ctx, acp.AgentMethodSessionNew, map[string]any{"cwd": paths.Worktree, "mcpServers": []any{}})
	if err != nil {
		return "", false, fmt.Errorf("start harness session: %w", describe(err))
	}
	if created.SessionID == "" {
		return "", false, errors.New("harness returned an empty session ID")
	}
	if err := writeFileAtomic(paths.harnessID(), []byte(created.SessionID)); err != nil {
		return "", false, err
	}
	return created.SessionID, false, nil
}

// selectModel selects the session's model through the model config option,
// or through session/set_model for harnesses that offer only that.
func selectModel(ctx context.Context, conn *acp.Connection, session, model string) error {
	err := setOption(ctx, conn, session, "model", model)
	if err == nil {
		return nil
	}
	_, fallback := acp.SendRequest[json.RawMessage](conn, ctx, "session/set_model", map[string]string{
		"sessionId": session, "modelId": model,
	})
	if fallback == nil {
		return nil
	}
	return err
}

func setOption(ctx context.Context, conn *acp.Connection, session, option, value string) error {
	_, err := acp.SendRequest[json.RawMessage](conn, ctx, acp.AgentMethodSessionSetConfigOption, map[string]string{
		"sessionId": session, "configId": option, "value": value,
	})
	if err != nil {
		return fmt.Errorf("select harness %s %q: %w", option, value, describe(err))
	}
	return nil
}

// refusePermission declines a tool the configured agent did not already allow.
func refusePermission(params json.RawMessage) any {
	var req struct {
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(params, &req)
	for _, option := range req.Options {
		if option.Kind == "reject_once" || option.Kind == "reject_always" {
			return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": option.OptionID}}
		}
	}
	return map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}
}

// describe keeps the JSON-RPC message of a harness error.
func describe(err error) error {
	var rpc *acp.RequestError
	if errors.As(err, &rpc) {
		return fmt.Errorf("JSON-RPC error %d: %s", rpc.Code, rpc.Message)
	}
	return err
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	acp "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

// harnessHooks receive what the harness sends during its session: updates
// gets session/update notifications, and permission answers
// session/request_permission. A nil permission refuses every request.
type harnessHooks struct {
	updates    func(json.RawMessage)
	permission func(context.Context, json.RawMessage) any
}

// handler answers the harness's ACP requests and notifications with the hooks.
func (hooks harnessHooks) handler() acp.MethodHandler {
	return func(ctx context.Context, method string, params json.RawMessage) (any, *acp.RequestError) {
		switch method {
		case acp.ClientMethodSessionUpdate:
			if hooks.updates != nil {
				hooks.updates(params)
			}
			return nil, nil
		case acp.ClientMethodSessionRequestPermission:
			if hooks.permission == nil {
				return refusePermission(params), nil
			}
			return hooks.permission(ctx, params), nil
		}
		return nil, acp.NewMethodNotFound(method)
	}
}

// harness is a session's harness process with its harness session open and
// the requested model and agent selected.
type harness struct {
	process *acpProcess
	session string
	ready   protocol.Event
	close   func()
}

// prompt runs one turn and returns the harness's stop reason.
func (h *harness) prompt(ctx context.Context, text string) (string, error) {
	response, err := acp.SendRequest[struct {
		StopReason string `json:"stopReason"`
	}](h.process.conn, ctx, acp.AgentMethodSessionPrompt, map[string]any{
		"sessionId": h.session,
		"prompt":    []map[string]string{{"type": "text", "text": text}},
	})
	if err != nil {
		return "", describe(err)
	}
	return response.StopReason, nil
}

// cancel asks the harness to stop the running turn. The turn's prompt
// returns once it has.
func (h *harness) cancel(ctx context.Context) {
	_ = h.process.conn.SendNotification(ctx, acp.AgentMethodSessionCancel, map[string]string{"sessionId": h.session})
}

// setModel switches the session's model.
func (h *harness) setModel(ctx context.Context, model string) error {
	return selectModel(ctx, h.process.conn, h.session, model)
}

// gone returns why the harness can no longer be used once it exits or closes
// its connection; it blocks until then.
func (h *harness) gone() <-chan error {
	lost := make(chan error, 1)
	go func() {
		select {
		case <-h.process.exited:
			lost <- errors.New("the harness exited")
		case <-h.process.conn.Done():
			lost <- errors.New("the harness closed its connection")
		}
	}()
	return lost
}

// openHarness locks the session for the harness's lifetime, starts the harness and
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
	// A harness that crashed may have left state behind; clear it first.
	adapter.cleanup(paths)
	cleanup = append(cleanup, func() { adapter.cleanup(paths) })
	argv, env, err := adapter.launch(req, paths, scratch)
	if err != nil {
		return nil, err
	}
	process, err := startACP(ctx, argv, paths.Workspace, env, hooks.handler())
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
			Type: protocol.EventReady, Workspace: paths.Workspace, Branch: protocol.Branch(paths.ID),
			Harness: process.agent, HarnessSession: harnessSession, Resumed: resumed,
		},
	}, nil
}

// openHarnessSession resumes the session's harness conversation, or starts a
// new one when there is none or it cannot be loaded.
func openHarnessSession(ctx context.Context, conn *acp.Connection, paths sessionPaths) (string, bool, error) {
	if saved, err := os.ReadFile(paths.harnessID()); err == nil && len(saved) > 0 {
		id := strings.TrimSpace(string(saved))
		_, err := acp.SendRequest[json.RawMessage](conn, ctx, acp.AgentMethodSessionLoad, map[string]any{
			"sessionId": id, "cwd": paths.Workspace, "mcpServers": []any{},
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
	}](conn, ctx, acp.AgentMethodSessionNew, map[string]any{"cwd": paths.Workspace, "mcpServers": []any{}})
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

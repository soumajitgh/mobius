package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	acp "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/browser"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/harness"
	"golang.org/x/sys/unix"
)

// harnessHooks receive what the harness sends during its session: updates
// gets session/update notifications, and permission answers
// session/request_permission. A nil permission refuses every request.
type harnessHooks struct {
	updates    func(json.RawMessage)
	permission func(context.Context, json.RawMessage) any
	// browser receives each start and stop of the session's browser.
	browser func(running bool)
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

// maxPromptImageBytes bounds one image attachment read from disk before base64
// encoding into an ACP image content block.
const maxPromptImageBytes = 12 << 20

// harnessSession is a session's harness process with its harness session open
// and the requested model and agent selected.
type harnessSession struct {
	process       *acpProcess
	session       string
	thinking      string
	attachmentDir string
	ready         protocol.Event
	close         func()
}

// prompt runs one turn with text, optional workspace file/directory references,
// and optional image attachments, returning the harness's stop reason.
func (h *harnessSession) prompt(ctx context.Context, text string, refs []protocol.FileReference, images []protocol.ImageAttachment) (string, error) {
	blocks, err := h.buildPromptBlocks(text, refs, images)
	if err != nil {
		return "", err
	}
	response, err := acp.SendRequest[struct {
		StopReason string `json:"stopReason"`
	}](h.process.conn, ctx, acp.AgentMethodSessionPrompt, map[string]any{
		"sessionId": h.session,
		"prompt":    blocks,
	})
	if err != nil {
		return "", describe(err)
	}
	return response.StopReason, nil
}

func (h *harnessSession) buildPromptBlocks(text string, refs []protocol.FileReference, images []protocol.ImageAttachment) ([]map[string]any, error) {
	blocks := make([]map[string]any, 0, 1+len(refs)+len(images))
	var refHints []string
	for _, ref := range refs {
		clean, ok := cleanWorkspaceRef(ref.Path)
		if !ok {
			return nil, fmt.Errorf("invalid workspace reference %q", ref.Path)
		}
		uri := (&url.URL{Scheme: "file", Path: path.Join(protocol.WorkspaceRoot, clean)}).String()
		kind := "file"
		if ref.Kind == "directory" {
			kind = "directory"
		}
		desc := "Workspace " + kind + ": " + clean
		blocks = append(blocks, map[string]any{
			"type":        "resource_link",
			"uri":         uri,
			"name":        path.Base(clean),
			"description": desc,
		})
		if kind == "directory" {
			refHints = append(refHints, "@"+clean+"/")
		} else {
			refHints = append(refHints, "@"+clean)
		}
	}

	if len(images) > 0 {
		if !h.process.capabilities.Image {
			return nil, errors.New("the active harness does not support image attachments")
		}
		attachDir := h.attachmentDir
		if attachDir == "" {
			attachDir = filepath.Join(protocol.SessionStatePath, protocol.AttachmentDir)
		}
		for _, img := range images {
			if !safeAttachmentFilename(img.Filename) {
				return nil, fmt.Errorf("invalid image attachment %q", img.ID)
			}
			full := filepath.Join(attachDir, img.Filename)
			info, err := os.Stat(full)
			if err != nil {
				return nil, fmt.Errorf("read image attachment %q: %w", img.ID, err)
			}
			if info.Size() > maxPromptImageBytes {
				return nil, fmt.Errorf("image attachment %q exceeds the size limit", img.ID)
			}
			raw, err := os.ReadFile(full)
			if err != nil {
				return nil, fmt.Errorf("read image attachment %q: %w", img.ID, err)
			}
			blocks = append(blocks, map[string]any{
				"type":     "image",
				"mimeType": img.MimeType,
				"data":     base64.StdEncoding.EncodeToString(raw),
			})
		}
	}

	promptText := strings.TrimSpace(text)
	if len(refHints) > 0 {
		header := "Referenced workspace paths: " + strings.Join(refHints, ", ")
		if promptText != "" {
			promptText = header + "\n\n" + promptText
		} else {
			promptText = header
		}
	}
	if promptText != "" || len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": promptText})
	}
	return blocks, nil
}

func cleanWorkspaceRef(raw string) (string, bool) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	raw = strings.TrimPrefix(raw, "./")
	raw = strings.TrimSuffix(raw, "/")
	if raw == "" || strings.HasPrefix(raw, "/") || strings.ContainsRune(raw, 0) {
		return "", false
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}

func safeAttachmentFilename(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, `/\`) && !strings.ContainsRune(name, 0) &&
		filepath.Base(name) == name
}

// cancel asks the harness to stop the running turn. The turn's prompt
// returns once it has.
func (h *harnessSession) cancel(ctx context.Context) {
	_ = h.process.conn.SendNotification(ctx, acp.AgentMethodSessionCancel, map[string]string{"sessionId": h.session})
}

// setModel switches the session's model and keeps its thinking level.
func (h *harnessSession) setModel(ctx context.Context, model string) error {
	return selectModelAndThinking(ctx, h.process.conn, h.session, model, h.thinking)
}

// gone returns why the harness can no longer be used once it exits or closes
// its connection; it blocks until then.
func (h *harnessSession) gone() <-chan error {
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
func openHarness(ctx context.Context, req protocol.StartRequest, hooks harnessHooks) (_ *harnessSession, err error) {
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

	adapter, err := harness.For(req.Harness)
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
	adapter.Cleanup(paths.home())
	cleanup = append(cleanup, func() { adapter.Cleanup(paths.home()) })
	argv, env, err := adapter.Launch(req, paths.home(), scratch)
	if err != nil {
		return nil, err
	}
	// The browser starts only when the harness first uses its tools. The
	// harness works without them if they cannot be set up.
	mcpServers := []any{}
	supervisor, err := browser.Start(browser.Dir(protocol.BrowserDir), hooks.browser)
	if err != nil {
		log.Printf("browser tools unavailable (uid=%d gid=%d): %v", os.Geteuid(), os.Getegid(), err)
	} else {
		cleanup = append(cleanup, supervisor.Close)
		mcpServers = append(mcpServers, browserMCPServer())
	}
	process, err := startACP(ctx, argv, paths.Workspace, env, hooks.handler())
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, process.stop)

	setup, err := harness.SessionFor(adapter, req)
	if err != nil {
		return nil, err
	}
	if err := authenticate(ctx, process.conn, setup); err != nil {
		return nil, err
	}
	sessionID, resumed, err := openHarnessSession(ctx, process.conn, paths, mcpServers, setup.Meta, req.KeepConversation)
	if err != nil {
		return nil, err
	}
	// A resumed session does not keep its model; select it every time.
	if err := selectModelAndThinking(ctx, process.conn, sessionID, req.Model, setup.Thinking); err != nil {
		return nil, err
	}
	if req.Agent != "" {
		if err := setOption(ctx, process.conn, sessionID, "mode", req.Agent); err != nil {
			return nil, err
		}
	}
	caps := process.capabilities
	return &harnessSession{
		process: process, session: sessionID, thinking: setup.Thinking, attachmentDir: filepath.Join(paths.State, protocol.AttachmentDir), close: closeAll,
		ready: protocol.Event{
			Type: protocol.EventReady, Workspace: paths.Workspace, Branch: protocol.Branch(paths.ID),
			Harness: process.agent, HarnessSession: sessionID, Resumed: resumed,
			PromptCapabilities: &caps,
		},
	}, nil
}

// openHarnessSession resumes the session's harness conversation, or starts a
// new one when there is none or it cannot be loaded.
func openHarnessSession(ctx context.Context, conn *acp.Connection, paths sessionPaths, mcpServers []any, meta map[string]any, keep bool) (string, bool, error) {
	request := map[string]any{"cwd": paths.Workspace, "mcpServers": mcpServers}
	if meta != nil {
		request["_meta"] = meta
	}
	if saved, err := os.ReadFile(paths.harnessID()); err == nil && len(saved) > 0 {
		id := strings.TrimSpace(string(saved))
		load := maps.Clone(request)
		load["sessionId"] = id
		_, err := acp.SendRequest[json.RawMessage](conn, ctx, acp.AgentMethodSessionLoad, load)
		if err == nil {
			return id, true, nil
		}
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		if keep {
			return "", false, fmt.Errorf("load the conversation: %w", describe(err))
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	created, err := acp.SendRequest[struct {
		SessionID string `json:"sessionId"`
	}](conn, ctx, acp.AgentMethodSessionNew, request)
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

// sessionPaths locates a session's files inside its sandbox container.
type sessionPaths struct {
	ID, Workspace, State string
}

func pathsFor(id string) (sessionPaths, error) {
	if !nanoid.Valid(id) {
		return sessionPaths{}, errors.New("session ID must be a 12-character nano ID")
	}
	return sessionPaths{
		ID:        id,
		Workspace: protocol.WorkspaceRoot,
		State:     protocol.SessionStatePath,
	}, nil
}

func (p sessionPaths) home() string { return filepath.Join(p.State, "home") }

func (p sessionPaths) harnessID() string { return filepath.Join(p.State, "harness-session") }

// browserMCPServer is the ACP stdio MCP server that gives the harness the
// session's browser.
func browserMCPServer() map[string]any {
	return map[string]any{
		"name":    harness.BrowserServer,
		"command": "/mobius-runner",
		"args":    []string{protocol.BrowserMCPCommand},
		"env":     []any{},
	}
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

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

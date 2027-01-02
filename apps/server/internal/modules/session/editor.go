package session

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/harnessconfig"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

const (
	// EditorGrace is how long an OpenVSCode Server instance stays running
	// inside a session container with no active proxy connections.
	EditorGrace = 30 * time.Minute
	// editorStartTimeout bounds waiting for OpenVSCode Server to start.
	editorStartTimeout = 30 * time.Second
)

// EditorTunnel multiplexes HTTP and WebSocket connections from the Go server
// into a session container's OpenVSCode Server over a single docker exec pipe.
type EditorTunnel struct {
	sessionID string
	basePath  string
	token     string

	mux    *yamux.Session
	cancel context.CancelFunc
	grace  time.Duration
	onIdle func()

	mu     sync.Mutex
	active int
	idle   *time.Timer
	closed bool
}

// Token returns the per-launch connection token required by OpenVSCode Server.
func (e *EditorTunnel) Token() string { return e.token }

// BasePath returns the URL prefix OpenVSCode Server was started with.
func (e *EditorTunnel) BasePath() string { return e.basePath }

// Alive reports whether the underlying yamux tunnel is still open.
func (e *EditorTunnel) Alive() bool {
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	return !closed && !e.mux.IsClosed()
}

// DialContext opens a multiplexed stream to OpenVSCode Server inside the
// session sandbox.
func (e *EditorTunnel) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil, errors.New("editor tunnel is closed")
	}
	e.active++
	if e.idle != nil {
		e.idle.Stop()
		e.idle = nil
	}
	e.mu.Unlock()

	stream, err := e.mux.Open()
	if err != nil {
		e.releaseStream()
		return nil, err
	}
	return &trackedConn{Conn: stream, onClose: e.releaseStream}, nil
}

func (e *EditorTunnel) releaseStream() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active > 0 {
		e.active--
	}
	if e.active == 0 && !e.closed && e.grace > 0 {
		e.armLocked()
	}
}

func (e *EditorTunnel) armLocked() {
	if e.idle != nil {
		e.idle.Stop()
	}
	e.idle = time.AfterFunc(e.grace, func() {
		e.mu.Lock()
		idle := e.active == 0 && !e.closed
		e.mu.Unlock()
		if idle && e.onIdle != nil {
			e.onIdle()
		}
	})
}

func (e *EditorTunnel) close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	if e.idle != nil {
		e.idle.Stop()
		e.idle = nil
	}
	e.mu.Unlock()
	_ = e.mux.Close()
	e.cancel()
}

type trackedConn struct {
	net.Conn
	once    sync.Once
	onClose func()
}

func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.onClose)
	return err
}

// OpenEditor returns a live EditorTunnel for a ready session, starting
// OpenVSCode Server inside the sandbox if needed.
func (m *Manager) OpenEditor(ctx context.Context, sessionID, basePath string) (*EditorTunnel, error) {
	if basePath == "" {
		return nil, fmt.Errorf("%w: editor base path is required", ErrInvalid)
	}
	s, err := m.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if s.Status != Ready {
		return nil, ErrNotReady
	}

	for {
		m.editorMu.Lock()
		if cur := m.editors[sessionID]; cur != nil {
			if cur.Alive() && cur.basePath == basePath {
				cur.mu.Lock()
				if cur.active == 0 && !cur.closed && cur.grace > 0 {
					cur.armLocked()
				}
				cur.mu.Unlock()
				m.editorMu.Unlock()
				return cur, nil
			}
			delete(m.editors, sessionID)
			m.editorMu.Unlock()
			cur.close()
			continue
		}
		if wait := m.editorStarting[sessionID]; wait != nil {
			m.editorMu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		wait := make(chan struct{})
		m.editorStarting[sessionID] = wait
		m.editorMu.Unlock()

		tunnel, err := m.startEditor(ctx, *s, basePath)

		m.editorMu.Lock()
		delete(m.editorStarting, sessionID)
		if err == nil {
			m.editors[sessionID] = tunnel
		}
		close(wait)
		m.editorMu.Unlock()
		return tunnel, err
	}
}

func (m *Manager) startEditor(ctx context.Context, s Session, basePath string) (*EditorTunnel, error) {
	token, err := newEditorToken()
	if err != nil {
		return nil, err
	}

	env, release := m.editorHarnessEnv(ctx, s)
	runCtx, cancel := context.WithCancel(m.ctx)
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	var stderrBuf bytes.Buffer
	var stderrMu sync.Mutex
	stderr := &syncBuffer{mu: &stderrMu, buf: &stderrBuf}

	execDone := make(chan error, 1)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer stdoutW.Close()
		defer release()
		_, execErr := m.runtime.ExecSession(runCtx, s.ProjectID, s.ID, []string{"/mobius-runner", protocol.EditorCommand}, stdinR, stdoutW, stderr)
		execDone <- execErr
		close(execDone)
	}()

	cleanup := func() {
		cancel()
		_ = stdinW.Close()
		_ = stdoutR.Close()
	}

	reqLine, err := json.Marshal(protocol.EditorRequest{
		BasePath: basePath,
		Token:    token,
		Env:      env,
	})
	if err != nil {
		cleanup()
		return nil, err
	}

	startCtx, startCancel := context.WithTimeout(ctx, editorStartTimeout)
	defer startCancel()

	readyCh := make(chan struct {
		msg protocol.EditorReady
		buf *bufio.Reader
		err error
	}, 1)

	go func() {
		if _, err := stdinW.Write(append(reqLine, '\n')); err != nil {
			readyCh <- struct {
				msg protocol.EditorReady
				buf *bufio.Reader
				err error
			}{err: fmt.Errorf("write editor request: %w", err)}
			return
		}
		buf := bufio.NewReaderSize(stdoutR, 64<<10)
		line, err := buf.ReadBytes('\n')
		if err != nil {
			readyCh <- struct {
				msg protocol.EditorReady
				buf *bufio.Reader
				err error
			}{err: fmt.Errorf("read editor ready: %w", err)}
			return
		}
		var msg protocol.EditorReady
		if err := json.Unmarshal(line, &msg); err != nil {
			readyCh <- struct {
				msg protocol.EditorReady
				buf *bufio.Reader
				err error
			}{err: fmt.Errorf("decode editor ready: %w", err)}
			return
		}
		readyCh <- struct {
			msg protocol.EditorReady
			buf *bufio.Reader
			err error
		}{msg: msg, buf: buf}
	}()

	var res struct {
		msg protocol.EditorReady
		buf *bufio.Reader
		err error
	}
	select {
	case res = <-readyCh:
	case <-startCtx.Done():
		cleanup()
		return nil, fmt.Errorf("start editor: %w", startCtx.Err())
	}

	if res.err != nil {
		cleanup()
		stderrMu.Lock()
		detail := strings.TrimSpace(stderrBuf.String())
		stderrMu.Unlock()
		if detail != "" {
			return nil, fmt.Errorf("%w: %s", res.err, detail)
		}
		return nil, res.err
	}
	if res.msg.Error != "" || !res.msg.Ready {
		cleanup()
		msg := res.msg.Error
		if msg == "" {
			msg = "editor did not report ready"
		}
		return nil, errors.New(msg)
	}

	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	cfg.KeepAliveInterval = 20 * time.Second
	cfg.ConnectionWriteTimeout = 15 * time.Second

	mux, err := yamux.Client(&editorPipe{
		r: res.buf,
		w: stdinW,
		closeFn: func() error {
			return errors.Join(stdinW.Close(), stdoutR.Close())
		},
	}, cfg)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("start editor yamux client: %w", err)
	}

	grace := m.editorGrace
	if grace == 0 {
		grace = EditorGrace
	}

	tunnel := &EditorTunnel{
		sessionID: s.ID,
		basePath:  basePath,
		token:     token,
		mux:       mux,
		cancel:    cancel,
		grace:     grace,
	}
	tunnel.onIdle = func() {
		m.dropEditor(s.ID, tunnel)
	}
	tunnel.mu.Lock()
	tunnel.armLocked()
	tunnel.mu.Unlock()

	go func() {
		<-execDone
		m.dropEditor(s.ID, tunnel)
	}()

	return tunnel, nil
}

func (m *Manager) dropEditor(sessionID string, target *EditorTunnel) {
	m.editorMu.Lock()
	if m.editors[sessionID] == target {
		delete(m.editors, sessionID)
	}
	m.editorMu.Unlock()
	target.close()
}

func (m *Manager) closeEditor(sessionID string) {
	m.editorMu.Lock()
	cur := m.editors[sessionID]
	delete(m.editors, sessionID)
	m.editorMu.Unlock()
	if cur != nil {
		cur.close()
	}
}

// editorHarnessEnv resolves the session's LLM profile, harness configs, runtime
// secrets, and Git auth so OpenCode, Codex, Claude Code, Antigravity, and Git
// are ready to use inside the web editor without extra login prompts. Call
// release when the editor ends: its terminals run the harness versions in
// Versions until then.
func (m *Manager) editorHarnessEnv(ctx context.Context, s Session) (env *protocol.EditorHarnessEnv, release func()) {
	env = &protocol.EditorHarnessEnv{Harness: s.Harness, Versions: map[string]string{}}
	var releases []func()
	for _, kind := range HarnessKinds {
		version, release := m.versions.Acquire(kind)
		releases = append(releases, release)
		if version != "" {
			env.Versions[kind] = version
		}
	}
	release = func() {
		for _, f := range releases {
			f()
		}
	}
	if m.profiles != nil && s.ProfileID != "" {
		profile, err := m.profiles.ResolveProfile(ctx, s.OwnerID, s.ProfileID)
		if err != nil {
			m.logger.Warnw("resolve editor llm profile", "session", s.ID, "profile", s.ProfileID, "error", err)
		} else {
			env.Provider = profile.Connection.Metadata.Provider
			env.Model = profile.Profile.Model
			env.Key = profile.Connection.APIKey

			if OpenCode.Supports(OpenCode{}, profile.Connection.Metadata, profile.Profile) == nil {
				a := harnessconfig.Default()
				if s.Approval == ApprovalAsk {
					a.Ask = []string{"shell", "edit"}
				}
				if cfg, _, err := harnessconfig.Config(profile, a); err == nil {
					env.OpenCodeConfig = cfg
				}
			}
			if profile.Connection.Metadata.Provider == "openai" && profile.Connection.APIKey != "" {
				if cfg, err := CodexConfig(profile.Profile); err == nil {
					env.CodexConfig = cfg
				}
			}
			if profile.Connection.Metadata.AuthType == llm.AuthCLI {
				env.Login = profile.Connection.Metadata.ID
				env.LoginHarness = HarnessClaude
				if profile.Connection.Metadata.Provider == llm.ProviderAntigravity {
					env.LoginHarness = HarnessAntigravity
				}
			}
			if profile.Connection.Metadata.Provider == llm.ProviderClaude || profile.Connection.Metadata.Provider == "anthropic" && profile.Connection.APIKey != "" {
				if cfg, err := ClaudeConfig(profile.Profile, claudeMode(s.Approval)); err == nil {
					env.ClaudeConfig = cfg
				}
			}
		}
	}

	var secretReq protocol.StartRequest
	m.attachSecrets(ctx, s, &secretReq)
	env.Secrets = secretReq.Secrets
	env.GitUser = secretReq.GitUser
	env.GitAuth = secretReq.GitAuth

	if env.Key == "" && len(env.OpenCodeConfig) == 0 && len(env.Secrets) == 0 && env.GitUser == nil && env.GitAuth == nil && len(env.Versions) == 0 {
		return nil, release
	}
	return env, release
}

func newEditorToken() (string, error) {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

type editorPipe struct {
	r       io.Reader
	w       io.Writer
	closeFn func() error
}

func (p *editorPipe) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *editorPipe) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *editorPipe) Close() error {
	if p.closeFn != nil {
		return p.closeFn()
	}
	return nil
}

type syncBuffer struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

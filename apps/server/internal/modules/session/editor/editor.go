// Package editor manages multiplexed yamux tunnels to OpenVSCode Server inside
// session sandboxes.
package editor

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
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

const (
	// DefaultGrace is how long an OpenVSCode Server instance stays running
	// inside a session container with no active proxy connections.
	DefaultGrace = 30 * time.Minute
	// startTimeout bounds waiting for OpenVSCode Server to start.
	startTimeout = 30 * time.Second
)

// ExecFunc runs a command inside a session's container.
type ExecFunc func(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)

// Tunnel multiplexes HTTP and WebSocket connections from the Go server into a
// session container's OpenVSCode Server over a single docker exec pipe.
type Tunnel struct {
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
func (e *Tunnel) Token() string { return e.token }

// BasePath returns the URL prefix OpenVSCode Server was started with.
func (e *Tunnel) BasePath() string { return e.basePath }

// Alive reports whether the underlying yamux tunnel is still open.
func (e *Tunnel) Alive() bool {
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	return !closed && !e.mux.IsClosed()
}

// DialContext opens a multiplexed stream to OpenVSCode Server inside the sandbox.
func (e *Tunnel) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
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

func (e *Tunnel) releaseStream() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active > 0 {
		e.active--
	}
	if e.active == 0 && !e.closed && e.grace > 0 {
		e.armLocked()
	}
}

func (e *Tunnel) armLocked() {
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

func (e *Tunnel) close() {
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

// Options configures an editor Manager.
type Options struct {
	Ctx   context.Context
	WG    *sync.WaitGroup
	Exec  ExecFunc
	Grace time.Duration
}

// Manager tracks live editor tunnels across sessions.
type Manager struct {
	ctx   context.Context
	wg    *sync.WaitGroup
	exec  ExecFunc
	grace time.Duration

	mu       sync.Mutex
	tunnels  map[string]*Tunnel
	starting map[string]chan struct{}
}

// New creates an editor tunnel manager.
func New(opts Options) *Manager {
	grace := opts.Grace
	if grace == 0 {
		grace = DefaultGrace
	}
	return &Manager{
		ctx:      opts.Ctx,
		wg:       opts.WG,
		exec:     opts.Exec,
		grace:    grace,
		tunnels:  map[string]*Tunnel{},
		starting: map[string]chan struct{}{},
	}
}

// Open returns a live Tunnel for a session, starting OpenVSCode Server if needed.
// envFn is called only when starting a new editor process; its returned release
// callback is invoked when the editor exits.
func (m *Manager) Open(ctx context.Context, projectID, sessionID, basePath string, envFn func(context.Context) (*protocol.EditorHarnessEnv, func())) (*Tunnel, error) {
	for {
		m.mu.Lock()
		if cur := m.tunnels[sessionID]; cur != nil {
			if cur.Alive() && cur.basePath == basePath {
				cur.mu.Lock()
				if cur.active == 0 && !cur.closed && cur.grace > 0 {
					cur.armLocked()
				}
				cur.mu.Unlock()
				m.mu.Unlock()
				return cur, nil
			}
			delete(m.tunnels, sessionID)
			m.mu.Unlock()
			cur.close()
			continue
		}
		if wait := m.starting[sessionID]; wait != nil {
			m.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		wait := make(chan struct{})
		m.starting[sessionID] = wait
		m.mu.Unlock()

		tunnel, err := m.start(ctx, projectID, sessionID, basePath, envFn)

		m.mu.Lock()
		delete(m.starting, sessionID)
		if err == nil {
			m.tunnels[sessionID] = tunnel
		}
		close(wait)
		m.mu.Unlock()
		return tunnel, err
	}
}

func (m *Manager) start(ctx context.Context, projectID, sessionID, basePath string, envFn func(context.Context) (*protocol.EditorHarnessEnv, func())) (*Tunnel, error) {
	token, err := newToken()
	if err != nil {
		return nil, err
	}

	var env *protocol.EditorHarnessEnv
	release := func() {}
	if envFn != nil {
		env, release = envFn(ctx)
		if release == nil {
			release = func() {}
		}
	}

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
		_, execErr := m.exec(runCtx, projectID, sessionID, []string{"/mobius-runner", protocol.EditorCommand}, stdinR, stdoutW, stderr)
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

	startCtx, startCancel := context.WithTimeout(ctx, startTimeout)
	defer startCancel()

	type readyResult struct {
		msg protocol.EditorReady
		buf *bufio.Reader
		err error
	}
	readyCh := make(chan readyResult, 1)

	go func() {
		if _, err := stdinW.Write(append(reqLine, '\n')); err != nil {
			readyCh <- readyResult{err: fmt.Errorf("write editor request: %w", err)}
			return
		}
		buf := bufio.NewReaderSize(stdoutR, 64<<10)
		line, err := buf.ReadBytes('\n')
		if err != nil {
			readyCh <- readyResult{err: fmt.Errorf("read editor ready: %w", err)}
			return
		}
		var msg protocol.EditorReady
		if err := json.Unmarshal(line, &msg); err != nil {
			readyCh <- readyResult{err: fmt.Errorf("decode editor ready: %w", err)}
			return
		}
		readyCh <- readyResult{msg: msg, buf: buf}
	}()

	var res readyResult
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

	tunnel := &Tunnel{
		sessionID: sessionID,
		basePath:  basePath,
		token:     token,
		mux:       mux,
		cancel:    cancel,
		grace:     m.grace,
	}
	tunnel.onIdle = func() {
		m.drop(sessionID, tunnel)
	}
	tunnel.mu.Lock()
	tunnel.armLocked()
	tunnel.mu.Unlock()

	go func() {
		<-execDone
		m.drop(sessionID, tunnel)
	}()

	return tunnel, nil
}

func (m *Manager) drop(sessionID string, target *Tunnel) {
	m.mu.Lock()
	if m.tunnels[sessionID] == target {
		delete(m.tunnels, sessionID)
	}
	m.mu.Unlock()
	target.close()
}

// CloseSession closes and forgets the editor tunnel for sessionID, if any.
func (m *Manager) CloseSession(sessionID string) {
	m.mu.Lock()
	cur := m.tunnels[sessionID]
	delete(m.tunnels, sessionID)
	m.mu.Unlock()
	if cur != nil {
		cur.close()
	}
}

func newToken() (string, error) {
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

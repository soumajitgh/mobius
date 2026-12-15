// Package editor supervises OpenVSCode Server inside a session sandbox and
// tunnels HTTP and WebSocket traffic to it over a yamux stream on stdin/stdout.
package editor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/soumajitgh/mobius/server/internal/runner/proc"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

const (
	readyTimeout = 25 * time.Second
	pollInterval = 100 * time.Millisecond
)

// Options configures the editor runner; zero values use the sandbox defaults.
type Options struct {
	Binary  string
	DataDir string
	Dir     string
	// StartServer overrides launching OpenVSCode Server in tests. It receives
	// the request and returns the local TCP address to tunnel to, a channel
	// closed if the backend exits, and a stop function.
	StartServer func(ctx context.Context, req protocol.EditorRequest) (addr string, exited <-chan error, stop func(), err error)
}

// Run reads an EditorRequest line from stdin, starts OpenVSCode Server bound to
// loopback, writes an EditorReady line to stdout, and then serves yamux streams
// proxied to OpenVSCode Server until stdin closes or the process exits.
func Run(ctx context.Context, stdin io.Reader, stdout io.Writer, opts Options) error {
	proc.AdoptOrphans()
	defer proc.ReapDescendants()

	in := bufio.NewReaderSize(stdin, 64<<10)
	line, err := readLine(in, protocol.MaxRequestBytes)
	if err != nil {
		writeReady(stdout, protocol.EditorReady{Error: fmt.Sprintf("read request: %v", err)})
		return err
	}
	var req protocol.EditorRequest
	if err := json.Unmarshal(line, &req); err != nil {
		writeReady(stdout, protocol.EditorReady{Error: fmt.Sprintf("invalid request: %v", err)})
		return err
	}
	if req.BasePath == "" || req.Token == "" {
		err := errors.New("editor request requires base_path and token")
		writeReady(stdout, protocol.EditorReady{Error: err.Error()})
		return err
	}

	start := opts.StartServer
	if start == nil {
		start = func(ctx context.Context, req protocol.EditorRequest) (string, <-chan error, func(), error) {
			return startOpenVSCode(ctx, req, opts)
		}
	}
	addr, exited, stop, err := start(ctx, req)
	if err != nil {
		writeReady(stdout, protocol.EditorReady{Error: err.Error()})
		return err
	}
	defer stop()

	if err := writeReady(stdout, protocol.EditorReady{Ready: true}); err != nil {
		return err
	}

	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	cfg.KeepAliveInterval = 20 * time.Second
	cfg.ConnectionWriteTimeout = 15 * time.Second

	rwc := &streamRWC{
		r: in,
		w: stdout,
		closeFn: func() error {
			var err1, err2 error
			if c, ok := stdin.(io.Closer); ok {
				err1 = c.Close()
			}
			if c, ok := stdout.(io.Closer); ok {
				err2 = c.Close()
			}
			return errors.Join(err1, err2)
		},
	}
	mux, err := yamux.Server(rwc, cfg)
	if err != nil {
		return fmt.Errorf("start yamux server: %w", err)
	}
	defer mux.Close()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	go func() {
		select {
		case <-runCtx.Done():
			_ = mux.Close()
		case <-exited:
			cancel()
			_ = mux.Close()
		}
	}()

	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		stream, err := mux.Accept()
		if err != nil {
			if runCtx.Err() != nil || errors.Is(err, io.EOF) || errors.Is(err, yamux.ErrSessionShutdown) {
				return nil
			}
			return err
		}
		wg.Add(1)
		go func(s net.Conn) {
			defer wg.Done()
			proxyStream(runCtx, s, addr)
		}(stream)
	}
}

func proxyStream(ctx context.Context, client net.Conn, addr string) {
	defer client.Close()
	dialer := net.Dialer{Timeout: 5 * time.Second}
	backend, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return
	}
	defer backend.Close()

	stop := context.AfterFunc(ctx, func() {
		_ = client.Close()
		_ = backend.Close()
	})
	defer stop()

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(backend, client)
		if tc, ok := backend.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(client, backend)
		_ = client.Close()
		done <- struct{}{}
	}()
	<-done
	_ = client.Close()
	_ = backend.Close()
	<-done
}

func startOpenVSCode(ctx context.Context, req protocol.EditorRequest, opts Options) (string, <-chan error, func(), error) {
	binary := opts.Binary
	if binary == "" {
		binary = protocol.EditorBinary
	}
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = protocol.EditorDataDir
	}
	dir := opts.Dir
	if dir == "" {
		dir = protocol.WorkspaceRoot
	}

	serverDataDir := filepath.Join(dataDir, "server")
	userDataDir := filepath.Join(dataDir, "data")
	extDir := filepath.Join(dataDir, "extensions")
	for _, d := range []string{dataDir, serverDataDir, userDataDir, extDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", nil, nil, fmt.Errorf("create editor dir %s: %w", d, err)
		}
	}
	if err := seedDefaultSettings(
		filepath.Join(serverDataDir, "data", "Machine"),
		filepath.Join(userDataDir, "Machine"),
		filepath.Join(userDataDir, "User"),
	); err != nil {
		return "", nil, nil, err
	}
	tokenFile := filepath.Join(dataDir, "connection-token")
	if err := os.WriteFile(tokenFile, []byte(req.Token), 0o600); err != nil {
		return "", nil, nil, fmt.Errorf("write connection token: %w", err)
	}

	port, err := pickLoopbackPort()
	if err != nil {
		return "", nil, nil, fmt.Errorf("pick editor port: %w", err)
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))

	cmd := exec.CommandContext(ctx, binary,
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--server-base-path", req.BasePath,
		"--connection-token-file", tokenFile,
		"--telemetry-level", "off",
		"--server-data-dir", serverDataDir,
		"--user-data-dir", userDataDir,
		"--extensions-dir", extDir,
		"--accept-server-license-terms",
	)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Discard child stdout/stderr so it never corrupts the yamux stdout stream.
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return "", nil, nil, fmt.Errorf("start openvscode-server: %w", err)
	}

	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
		close(exited)
	}()

	stop := func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			select {
			case <-exited:
			case <-time.After(3 * time.Second):
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				<-exited
			}
		}
		_ = os.Remove(tokenFile)
	}

	if err := waitReady(ctx, addr, exited); err != nil {
		stop()
		return "", nil, nil, err
	}
	return addr, exited, stop, nil
}

// defaultEditorSettings configures OpenVSCode Server to open in dark mode by
// default to match the Mobius dashboard.
const defaultEditorSettings = "{\n  \"workbench.colorTheme\": \"Default Dark Modern\"\n}\n"

func seedDefaultSettings(dirs ...string) error {
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create editor settings dir %s: %w", dir, err)
		}
		path := filepath.Join(dir, "settings.json")
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("create editor settings %s: %w", path, err)
		}
		_, writeErr := f.WriteString(defaultEditorSettings)
		closeErr := f.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			return fmt.Errorf("write editor settings %s: %w", path, err)
		}
	}
	return nil
}

func waitReady(ctx context.Context, addr string, exited <-chan error) error {
	deadline := time.NewTimer(readyTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	dialer := net.Dialer{Timeout: 250 * time.Millisecond}
	for {
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-exited:
			if err != nil {
				return fmt.Errorf("openvscode-server exited before becoming ready: %w", err)
			}
			return errors.New("openvscode-server exited before becoming ready")
		case <-deadline.C:
			return errors.New("timed out waiting for openvscode-server to listen")
		case <-ticker.C:
		}
	}
}

func pickLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var out []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		out = append(out, chunk...)
		if len(out) > limit {
			return nil, errors.New("request line is too large")
		}
		if !isPrefix {
			return out, nil
		}
	}
}

func writeReady(w io.Writer, msg protocol.EditorReady) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// streamRWC adapts a separate reader and writer into an io.ReadWriteCloser for
// yamux.
type streamRWC struct {
	r       io.Reader
	w       io.Writer
	closeFn func() error
}

func (s *streamRWC) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s *streamRWC) Write(p []byte) (int, error) { return s.w.Write(p) }
func (s *streamRWC) Close() error {
	if s.closeFn != nil {
		return s.closeFn()
	}
	return nil
}

package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// startTimeout bounds how long a starting browser may take to answer.
	startTimeout = 20 * time.Second
	// stopGrace is how long a stopping browser may take to exit before it
	// is killed.
	stopGrace = 3 * time.Second
	// controlTimeout bounds one control connection.
	controlTimeout = startTimeout + 10*time.Second
	// ensureRequest asks the supervisor for the browser's endpoint,
	// starting the browser first if it is not running.
	ensureRequest = "ensure"
)

// chromiumFlags are the browser's command-line flags besides its profile.
var chromiumFlags = []string{
	"--headless",
	// Chromium's sandbox needs namespaces a container without capabilities
	// cannot create; the container is the boundary.
	"--no-sandbox",
	// Docker gives containers a 64 MiB /dev/shm, too small for renderers.
	"--disable-dev-shm-usage",
	"--remote-debugging-address=127.0.0.1",
	"--remote-debugging-port=0",
	fmt.Sprintf("--window-size=%d,%d", WindowWidth, WindowHeight),
	"--no-first-run",
	"--no-default-browser-check",
	"--disable-background-networking",
	"--disable-component-update",
	// Keep tabs the view follows drawing when they are not in front.
	"--disable-background-timer-throttling",
	"--disable-backgrounding-occluded-windows",
	"--disable-renderer-backgrounding",
}

// Supervisor runs a session's browser for the session host. It starts the
// browser when asked over its control socket and reports each start and stop.
type Supervisor struct {
	dir      Dir
	onChange func(running bool)
	ln       net.Listener

	// mu serializes starting and stopping the browser.
	mu     sync.Mutex
	cmd    *exec.Cmd
	exited chan struct{}
	closed bool

	// stateMu guards the reported state, which the exit goroutine changes
	// without mu.
	stateMu sync.Mutex
	running bool
}

// The fixed path in shared /tmp may already exist when a host restarts.
// Only reuse a private directory owned by this session's user.
func prepareDir(dir Dir) error {
	path := string(dir)
	if err := os.Mkdir(path, 0o700); !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("expected private browser directory owned by the session user at %s", path)
	}
	return nil
}

// Start prepares the browser state directory and listens for the browser
// tools on its control socket. onChange receives each start and stop; it
// must not block.
func Start(dir Dir, onChange func(running bool)) (*Supervisor, error) {
	for _, p := range []string{Executable, nodePath, mcpEntry} {
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("check browser dependency: %w", err)
		}
	}
	if err := prepareDir(dir); err != nil {
		return nil, err
	}
	for _, d := range []string{dir.profile(), dir.output()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("prepare browser state: %w", err)
		}
	}
	_ = os.Remove(dir.socket())
	ln, err := net.Listen("unix", dir.socket())
	if err != nil {
		return nil, fmt.Errorf("listen for browser tools: %w", err)
	}
	if err := os.Chmod(dir.socket(), 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	s := &Supervisor{dir: dir, onChange: onChange, ln: ln}
	go s.serve()
	return s, nil
}

func (s *Supervisor) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.answer(conn)
	}
}

// controlReply answers an ensure request.
type controlReply struct {
	Endpoint string `json:"endpoint,omitempty"`
	Error    string `json:"error,omitempty"`
}

func (s *Supervisor) answer(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))
	line, err := bufio.NewReader(&limitedReader{r: conn, n: 256}).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != ensureRequest {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	var reply controlReply
	if origin, err := s.Ensure(ctx); err != nil {
		reply.Error = err.Error()
	} else {
		reply.Endpoint = origin
	}
	_ = json.NewEncoder(conn).Encode(reply)
}

// Ensure returns the browser's DevTools HTTP origin, starting the browser if
// it is not running.
func (s *Supervisor) Ensure(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", errors.New("the session is ending")
	}
	if s.cmd != nil {
		origin, _, err := Endpoint(ctx, s.dir)
		if err == nil {
			return origin, nil
		}
		// The process lives but does not answer: replace it.
		s.stopLocked()
	}
	return s.launchLocked(ctx)
}

func (s *Supervisor) launchLocked(ctx context.Context) (string, error) {
	// A browser that did not exit cleanly, possibly in an older container
	// with another hostname, leaves locks that refuse the profile.
	for _, name := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie", "DevToolsActivePort"} {
		_ = os.Remove(filepath.Join(s.dir.profile(), name))
	}
	logFile, err := os.OpenFile(s.dir.log(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer logFile.Close()
	args := append(append([]string{}, chromiumFlags...), "--user-data-dir="+s.dir.profile(), "about:blank")
	cmd := exec.Command(Executable, args...)
	cmd.Env = append(os.Environ(),
		"HOME="+string(s.dir),
		"XDG_CONFIG_HOME="+filepath.Join(string(s.dir), "config"),
		"XDG_CACHE_HOME="+filepath.Join(string(s.dir), "cache"),
	)
	cmd.Dir = string(s.dir)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	// Its own process group, so stopping it reaches every helper process.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start the browser: %w", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
		s.noteExit(cmd)
	}()
	s.cmd, s.exited = cmd, exited

	deadline := time.Now().Add(startTimeout)
	for {
		origin, _, err := Endpoint(ctx, s.dir)
		if err == nil {
			s.setRunning(true)
			return origin, nil
		}
		select {
		case <-exited:
			return "", fmt.Errorf("the browser exited while starting: %s", s.logTail())
		case <-ctx.Done():
			s.stopLocked()
			return "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			s.stopLocked()
			return "", errors.New("the browser did not start in time")
		}
	}
}

// noteExit forgets a browser process that exited by itself and reports the
// stop.
func (s *Supervisor) noteExit(cmd *exec.Cmd) {
	s.mu.Lock()
	current := s.cmd == cmd
	if current {
		s.cmd, s.exited = nil, nil
	}
	s.mu.Unlock()
	if current {
		s.setRunning(false)
	}
}

// setRunning reports a change of state, once per change.
func (s *Supervisor) setRunning(running bool) {
	s.stateMu.Lock()
	changed := s.running != running
	s.running = running
	notify := s.onChange
	s.stateMu.Unlock()
	if changed && notify != nil {
		notify(running)
	}
}

// stopLocked stops the browser, waits for it to exit and reports the stop.
// The exit goroutine closes exited before it takes mu, so waiting here while
// holding mu cannot deadlock.
func (s *Supervisor) stopLocked() {
	cmd, exited := s.cmd, s.exited
	if cmd == nil {
		return
	}
	s.cmd, s.exited = nil, nil
	pgid := -cmd.Process.Pid
	_ = syscall.Kill(pgid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(stopGrace):
		_ = syscall.Kill(pgid, syscall.SIGKILL)
		<-exited
	}
	// Helpers that outlived the browser process.
	_ = syscall.Kill(pgid, syscall.SIGKILL)
	s.setRunning(false)
}

// Close stops the browser and the control socket. It does not report the
// stop: the host that owns the supervisor is ending.
func (s *Supervisor) Close() {
	s.stateMu.Lock()
	s.onChange = nil
	s.stateMu.Unlock()
	_ = s.ln.Close()
	s.mu.Lock()
	s.closed = true
	s.stopLocked()
	s.mu.Unlock()
	_ = os.Remove(s.dir.socket())
}

// logTail returns the end of the browser's log, for start errors.
func (s *Supervisor) logTail() string {
	data, err := os.ReadFile(s.dir.log())
	if err != nil || len(data) == 0 {
		return "no output"
	}
	if len(data) > 600 {
		data = data[len(data)-600:]
	}
	return strings.TrimSpace(string(data))
}

// limitedReader stops reading after n bytes, so a client cannot make the
// supervisor buffer an endless line.
type limitedReader struct {
	r interface{ Read([]byte) (int, error) }
	n int
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("control request too long")
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= n
	return n, err
}

package session

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
)

const (
	// hostIdle is how long a session's harness stays up without a turn. The
	// next message starts it again and resumes the conversation.
	hostIdle = 15 * time.Minute
	// hostStopGrace is how long a stopping host may take before it is killed.
	hostStopGrace = 10 * time.Second
	// setModelTimeout bounds a live model switch; a switch that takes longer
	// starts the harness again instead.
	setModelTimeout = 8 * time.Second
)

// host is a running session host: the runner process that keeps one
// session's harness open between turns. The Manager owns hosts; it reaches
// one only through send and the event sink.
type host struct {
	projectID string
	// launch is what the harness runs now. Guarded by Manager.mu.
	launch protocol.StartRequest
	// release ends the use of the harness version the host runs.
	release func()
	// idle stops the host after hostIdle without a turn. Guarded by Manager.mu.
	idle *time.Timer

	stdin   *io.PipeWriter
	writeMu sync.Mutex
	kill    context.CancelFunc
	// done closes once the runner exited and its output is read; exit is set
	// before.
	done chan struct{}
	exit hostExit

	mu sync.Mutex
	// sink receives the host's events after ready. It runs under mu, so
	// setSink returns only once no earlier sink is running.
	sink       func(protocol.Event)
	onCommands func([]protocol.AvailableCommand)
	onBrowser  func(running bool)
	failure    string
}

// hostExit is how a host ended.
type hostExit struct {
	code   int
	err    error
	stderr string
	// failure is the host's own error report, if it sent one.
	failure string
}

func (h *host) setSink(f func(protocol.Event)) {
	h.mu.Lock()
	h.sink = f
	h.mu.Unlock()
}

func (h *host) dispatch(e protocol.Event) {
	if e.Type == protocol.EventBrowser {
		h.mu.Lock()
		cb := h.onBrowser
		h.mu.Unlock()
		if cb != nil && e.Browser != nil {
			cb(e.Browser.Running)
		}
		return
	}
	if e.Type == protocol.EventCommandsUpdated {
		h.mu.Lock()
		cb := h.onCommands
		h.mu.Unlock()
		if cb != nil {
			cb(e.Commands)
		}
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.Type == protocol.EventError {
		h.failure = e.Error
		return
	}
	if h.sink != nil {
		h.sink(e)
	}
}

func (h *host) send(c protocol.Command) error {
	line, err := json.Marshal(c)
	if err != nil {
		return err
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	_, err = h.stdin.Write(append(line, '\n'))
	return err
}

func (h *host) exited() bool {
	select {
	case <-h.done:
		return true
	default:
		return false
	}
}

// stop asks the host to shut down and kills it if it does not.
func (h *host) stop() {
	go func() {
		_ = h.send(protocol.Command{Type: protocol.CommandShutdown})
		_ = h.stdin.Close()
	}()
	select {
	case <-h.done:
	case <-time.After(hostStopGrace):
		h.kill()
		<-h.done
	}
}

// startHost starts a session host and waits for its harness to be ready.
// The host lives until it is stopped, it fails, or the Manager closes; ctx
// bounds only the start. It returns the ready event, or the problem to show.
func (m *Manager) startHost(ctx context.Context, s Session, launch protocol.StartRequest) (*host, protocol.Event, string) {
	launch.Session = s.ID
	if err := m.attachSecrets(ctx, s, &launch); err != nil {
		if errors.Is(err, gitprovider.ErrUnavailableConnection) {
			return nil, protocol.Event{}, "The selected Git connection is unavailable."
		}
		return nil, protocol.Event{}, "The session credentials could not be loaded."
	}
	if problem := m.prepareWorkspace(ctx, s); problem != "" {
		return nil, protocol.Event{}, problem
	}
	if err := m.runtime.EnsureSessionRunning(ctx, s.ProjectID, s.ID); err != nil {
		return nil, protocol.Event{}, m.hostProblem(ctx, s, hostExit{err: err}, "start")
	}
	if problem := m.installToolchain(ctx, s); problem != "" {
		return nil, protocol.Event{}, problem
	}
	if problem := m.runSetupScript(ctx, s); problem != "" {
		return nil, protocol.Event{}, problem
	}
	version, release := m.versions.Acquire(launch.Harness)
	launch.HarnessVersion = version
	// A version the server installed must not replace a conversation that the
	// version before it can still load.
	launch.KeepConversation = version != ""
	h, ready, problem, faulty := m.launchHost(ctx, s, launch, release)
	if !faulty {
		return h, ready, problem
	}
	previous, release, ok := m.versions.Fallback(launch.Harness, version)
	if !ok {
		return h, ready, problem
	}
	launch.HarnessVersion, launch.KeepConversation = previous, false
	h, ready, again, _ := m.launchHost(ctx, s, launch, release)
	if again != "" {
		// Both versions fail, so the version is not the cause.
		return nil, protocol.Event{}, problem
	}
	if s.HarnessSessionID != "" && !ready.Resumed {
		// Neither version can load this conversation, so it is what is broken.
		return h, ready, ""
	}
	if err := m.versions.Reject(ctx, launch.Harness, version, problem); err != nil {
		m.logger.Errorw("switch back harness version", "session", s.ID, "harness", launch.Harness, "version", version, "error", err)
	}
	return h, ready, ""
}

// launchHost starts one harness version in the session's running container. It
// calls release when the host ends. faulty reports a problem that another
// version of the harness may not have.
func (m *Manager) launchHost(ctx context.Context, s Session, launch protocol.StartRequest, release func()) (_ *host, _ protocol.Event, problem string, faulty bool) {
	line, err := json.Marshal(launch)
	if err != nil {
		release()
		return nil, protocol.Event{}, "The session could not be prepared.", false
	}
	hostCtx, kill := context.WithCancel(m.ctx)
	stdin, stdinW := io.Pipe()
	stdout, stdoutW := io.Pipe()
	h := &host{
		projectID: s.ProjectID, launch: launch, stdin: stdinW, kill: kill, release: release, done: make(chan struct{}),
		onCommands: func(cmds []protocol.AvailableCommand) { m.noteCommands(s.ID, cmds) },
		onBrowser:  func(running bool) { m.noteBrowser(s.ID, running) },
	}

	type result struct {
		code int
		err  error
	}
	exited := make(chan result, 1)
	var stderr tail
	m.wg.Add(2)
	go func() {
		defer m.wg.Done()
		code, err := m.runtime.ExecSession(hostCtx, s.ProjectID, s.ID, []string{"/mobius-runner", protocol.HostCommand}, stdin, stdoutW, &stderr)
		_ = stdoutW.Close()
		// The runner reads stdin until it exits; closing it ends the copy and
		// fails later sends at once.
		_ = stdinW.Close()
		exited <- result{code, err}
	}()
	go func() {
		h.writeMu.Lock()
		defer h.writeMu.Unlock()
		_, _ = stdinW.Write(append(line, '\n'))
	}()

	ready := make(chan protocol.Event, 1)
	go func() {
		defer m.wg.Done()
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64<<10), maxEventLine)
		started := false
		for scanner.Scan() {
			var e protocol.Event
			if json.Unmarshal(scanner.Bytes(), &e) != nil {
				continue
			}
			if !started && e.Type == protocol.EventReady {
				started = true
				ready <- e
				continue
			}
			h.dispatch(e)
		}
		if err := scanner.Err(); err != nil {
			m.logger.Warnw("read session host", "session", s.ID, "error", err)
			// The runner blocks on a full pipe; let it finish.
			kill()
		}
		_, _ = io.Copy(io.Discard, stdout)
		r := <-exited
		h.mu.Lock()
		h.exit = hostExit{code: r.code, err: r.err, stderr: stderr.String(), failure: h.failure}
		h.mu.Unlock()
		// The host stops the browser when it exits.
		m.noteBrowser(s.ID, false)
		kill()
		h.release()
		close(h.done)
	}()

	if e, ok := awaitReady(ctx, ready, h.done); ok {
		return h, e, "", false
	}
	if h.exited() {
		faulty = h.exit.err == nil && ctx.Err() == nil && m.ctx.Err() == nil
		return nil, protocol.Event{}, m.hostProblem(ctx, s, h.exit, "start"), faulty
	}
	kill()
	<-h.done
	return nil, protocol.Event{}, m.hostProblem(ctx, s, h.exit, "start"), false
}

// awaitReady waits until a host reports ready, exits or runs out of time. A host
// that reported ready did start, even if it exited before the caller noticed.
func awaitReady(ctx context.Context, ready <-chan protocol.Event, done <-chan struct{}) (protocol.Event, bool) {
	select {
	case e := <-ready:
		return e, true
	case <-done:
	case <-ctx.Done():
	}
	select {
	case e := <-ready:
		return e, true
	default:
		return protocol.Event{}, false
	}
}

// hostProblem explains why a host ended, for a start or a turn.
func (m *Manager) hostProblem(ctx context.Context, s Session, exit hostExit, during string) string {
	switch {
	case exit.failure != "" && during == "start":
		return "The harness could not start: " + exit.failure
	case exit.failure != "":
		return "The harness stopped: " + exit.failure
	case errors.Is(exit.err, sandbox.ErrNoBaseImage):
		return "The sandbox image " + sandbox.BaseImageTag + " is missing. Build it with make sandbox-base, or pull it with make sandbox-base-pull."
	case errors.As(exit.err, new(*sandbox.ImageError)):
		return imageProblem(exit.err)
	case m.ctx.Err() != nil:
		return "The server stopped while the harness was running."
	case errors.Is(ctx.Err(), context.DeadlineExceeded) && during == "start":
		return fmt.Sprintf("The harness did not start within %s.", startTimeout)
	case exit.err != nil:
		m.logger.Warnw("run session host", "session", s.ID, "project", s.ProjectID, "error", exit.err)
		return "The sandbox could not run the harness. Check that Docker is running and try again."
	case exit.code != 0 && strings.Contains(exit.stderr, "usage: mobius-runner"):
		return "The sandbox image " + sandbox.BaseImageTag + " predates the session host. Rebuild it with make sandbox-base."
	case exit.code != 0:
		return fmt.Sprintf("The runner exited with code %d. %s", exit.code, exit.stderr)
	}
	return "The harness stopped unexpectedly."
}

// gitIdentityProvider is optionally implemented by GitCredentials to supply
// commit author metadata for sandbox sessions.
type gitIdentityProvider interface {
	GitIdentity(ctx context.Context, owner uuid.UUID, remote string) (name, email string)
}

// sandboxGitAuthProvider is optionally implemented by GitCredentials to supply
// provider-specific GIT_ASKPASS credentials for sandbox sessions.
type sandboxGitAuthProvider interface {
	SandboxGitAuth(ctx context.Context, owner uuid.UUID, remote string) (*gitprovider.GitAuthSpec, error)
}

// attachSecrets uses the same pinned connection as the workspace clone.
func (m *Manager) attachSecrets(ctx context.Context, s Session, launch *protocol.StartRequest) error {
	ctx = gitprovider.WithConnection(ctx, s.GitConnectionID)
	repoURL := s.RepositoryURL
	if m.secrets != nil {
		bundle, err := m.secrets.Resolve(ctx, secretstore.ResolveRequest{
			OwnerID:       s.OwnerID,
			ProjectID:     s.ProjectID,
			SessionID:     s.ID,
			RepositoryURL: repoURL,
		})
		if err != nil {
			if s.GitConnectionID != "" {
				return err
			}
			m.logger.Warnw("resolve session secrets", "session", s.ID, "error", err)
		} else if bundle != nil {
			launch.Secrets = bundle.Env()
			launch.Redact = bundle.Values()
		}
	}
	if authp, ok := m.git.(sandboxGitAuthProvider); ok {
		if spec, err := authp.SandboxGitAuth(ctx, s.OwnerID, repoURL); err != nil {
			if s.GitConnectionID != "" {
				return err
			}
			m.logger.Warnw("resolve sandbox git auth", "session", s.ID, "error", err)
		} else if spec != nil {
			launch.GitAuth = &protocol.GitAuth{Username: spec.Username, TokenEnv: spec.TokenEnv}
		}
	}
	var gitName, gitEmail string
	if m.gitIdentity != nil {
		gitName, gitEmail = m.gitIdentity(ctx, s.OwnerID)
	}
	if (gitName == "" || gitEmail == "") && repoURL != "" {
		if idp, ok := m.git.(gitIdentityProvider); ok {
			pName, pEmail := idp.GitIdentity(ctx, s.OwnerID, repoURL)
			if gitName == "" {
				gitName = pName
			}
			if gitEmail == "" {
				gitEmail = pEmail
			}
		}
	}
	if gitName != "" || gitEmail != "" {
		launch.GitUser = &protocol.GitIdentity{Name: gitName, Email: gitEmail}
	}
	return nil
}

// prepareWorkspace clones the project's repository for the session the first
// time it starts.
func (m *Manager) prepareWorkspace(ctx context.Context, s Session) string {
	if m.workspace == nil {
		return ""
	}
	p, err := m.projects.Get(ctx, s.ProjectID)
	if err != nil {
		m.logger.Warnw("load session project", "session", s.ID, "project", s.ProjectID, "error", err)
		return "The session's project could not be loaded."
	}
	snapshot := *p
	snapshot.RepositoryURL, snapshot.GitConnectionID = s.RepositoryURL, s.GitConnectionID
	var credentials func(context.Context) (*gitprovider.HTTPAuth, error)
	if m.git != nil {
		credentials = func(ctx context.Context) (*gitprovider.HTTPAuth, error) {
			return m.git.RepositoryAuth(gitprovider.WithConnection(ctx, s.GitConnectionID), s.OwnerID, s.RepositoryURL)
		}
	}
	if err := m.workspace.PrepareSessionWorkspace(ctx, snapshot, s.ID, protocol.Branch(s.ID), credentials); err != nil {
		m.logger.Warnw("prepare session workspace", "session", s.ID, "project", s.ProjectID, "error", err)
		return "The repository could not be cloned: " + err.Error()
	}
	return ""
}

// imageProblem explains why the project's sandbox image cannot run.
func imageProblem(err error) string {
	var e *sandbox.ImageError
	errors.As(err, &e)
	switch {
	case errors.Is(err, sandbox.ErrImageNotConfigured):
		return fmt.Sprintf("The project's sandbox image %q is not configured on this server. Choose another image for the project, or add it to MOBIUS_SERVER_SANDBOX_IMAGES.", e.Name)
	case errors.Is(err, sandbox.ErrImageMissing):
		return fmt.Sprintf("The project's sandbox image %s is missing. Build or pull it on the server's Docker host.", e.Reference)
	default:
		return fmt.Sprintf("The project's sandbox image %s is not built from %s. Rebuild it FROM %s.", e.Reference, sandbox.BaseImageTag, sandbox.BaseImageTag)
	}
}

// toolchainFiles are the files in a repository's root that pin tools for
// mise: its configuration files, and asdf's .tool-versions. mise also reads
// every .toml file in .config/mise/conf.d.
var toolchainFiles = []string{
	"mise.toml", ".mise.toml", "mise.local.toml", ".mise.local.toml",
	".config/mise.toml", ".config/mise/config.toml", "mise/config.toml", ".mise/config.toml",
	".tool-versions",
}

// pinsToolchain reports whether the clone in wsDir pins tools for mise.
func pinsToolchain(wsDir string) bool {
	regular := func(path string) bool {
		info, err := os.Lstat(path)
		return err == nil && info.Mode().IsRegular()
	}
	for _, name := range toolchainFiles {
		if regular(filepath.Join(wsDir, filepath.FromSlash(name))) {
			return true
		}
	}
	matches, _ := filepath.Glob(filepath.Join(wsDir, ".config", "mise", "conf.d", "*.toml"))
	return slices.ContainsFunc(matches, regular)
}

// toolchainScript installs the tools the repository pins into the project's
// tool cache. mise skips tools already installed, so it runs at every start:
// a pin the agent changed since the last start installs then. An image
// without mise exits 127.
const toolchainScript = `command -v mise >/dev/null 2>&1 || exit 127
cd /workspace && exec mise install`

// installToolchain runs mise install in the session's container when the
// repository pins tools. Sessions of one project install one at a time: they
// share the tool cache, and concurrent installs of one tool can fail.
func (m *Manager) installToolchain(ctx context.Context, s Session) string {
	if m.workspace == nil {
		return ""
	}
	wsDir := m.workspace.SessionWorkspace(s.ProjectID, s.ID)
	if wsDir == "" || !pinsToolchain(wsDir) {
		return ""
	}
	unlock, err := m.toolchains.lock(ctx, s.ProjectID)
	if err != nil {
		return fmt.Sprintf("The toolchain install (mise install) did not finish within %s. Start the session again to continue it.", startTimeout)
	}
	defer unlock()
	var stderr tail
	code, err := m.runtime.ExecSession(ctx, s.ProjectID, s.ID, []string{"bash", "-c", toolchainScript}, nil, io.Discard, &stderr)
	switch {
	case err != nil && ctx.Err() != nil:
		return fmt.Sprintf("The toolchain install (mise install) did not finish within %s. Start the session again to continue it.", startTimeout)
	case err != nil:
		m.logger.Warnw("run mise install", "session", s.ID, "project", s.ProjectID, "error", err)
		return "The toolchain install (mise install) could not be run."
	case code == 127:
		return "The sandbox image has no mise, so it cannot install the toolchain the repository pins. Rebuild it with make sandbox-base, and rebuild any project image FROM it."
	case code != 0 && stderr.String() != "":
		return fmt.Sprintf("The toolchain install (mise install) exited with code %d: %s", code, stderr.String())
	case code != 0:
		return fmt.Sprintf("The toolchain install (mise install) exited with code %d.", code)
	}
	return ""
}

// projectLocks serializes work per project. Its zero value is ready to use.
type projectLocks struct {
	mu    sync.Mutex
	locks map[string]chan struct{}
}

// lock waits for the project's lock, or until ctx ends.
func (l *projectLocks) lock(ctx context.Context, projectID string) (func(), error) {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = map[string]chan struct{}{}
	}
	held, ok := l.locks[projectID]
	if !ok {
		held = make(chan struct{}, 1)
		l.locks[projectID] = held
	}
	l.mu.Unlock()
	select {
	case held <- struct{}{}:
		return func() { <-held }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// setupScript runs the repository's .mobius/setup.sh once per container, with
// the session's home as HOME and the project's toolchain on PATH. A stopped
// container keeps what the script set up; a container replaced by a newer
// image runs it again.
const setupScript = `marker=/tmp/.mobius-setup-done
[ -e "$marker" ] && exit 0
bash /workspace/.mobius/setup.sh && touch "$marker"`

// runSetupScript runs .mobius/setup.sh in the session's container, if the
// repository has one.
func (m *Manager) runSetupScript(ctx context.Context, s Session) string {
	if m.workspace == nil {
		return ""
	}
	wsDir := m.workspace.SessionWorkspace(s.ProjectID, s.ID)
	if wsDir == "" {
		return ""
	}
	info, err := os.Lstat(filepath.Join(wsDir, ".mobius", "setup.sh"))
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	var stderr tail
	code, err := m.runtime.ExecSession(ctx, s.ProjectID, s.ID, []string{"bash", "-c", setupScript}, nil, io.Discard, &stderr)
	switch {
	case err != nil:
		m.logger.Warnw("run .mobius/setup.sh", "session", s.ID, "project", s.ProjectID, "error", err)
		return "The session setup script (.mobius/setup.sh) could not be run."
	case code != 0 && stderr.String() != "":
		return fmt.Sprintf("The session setup script (.mobius/setup.sh) exited with code %d: %s", code, stderr.String())
	case code != 0:
		return fmt.Sprintf("The session setup script (.mobius/setup.sh) exited with code %d.", code)
	}
	return ""
}

// adoptHost makes h the session's live host and starts its idle timer.
// Callers hold m.mu. When the host ends, the Manager forgets it.
func (m *Manager) adoptHost(id, projectID string, h *host) {
	if old := m.hosts[id]; old != nil && old != h {
		go old.stop()
	}
	h.projectID = projectID
	m.hosts[id] = h
	m.armIdle(id, h)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		<-h.done
		m.mu.Lock()
		defer m.mu.Unlock()
		if h.idle != nil {
			h.idle.Stop()
		}
		if m.hosts[id] == h {
			delete(m.hosts, id)
		}
	}()
}

// liveHost returns the session's host if it still runs. Callers hold m.mu.
func (m *Manager) liveHost(id string) *host {
	h := m.hosts[id]
	if h == nil || h.exited() {
		return nil
	}
	return h
}

// armIdle (re)starts h's idle timer. Callers hold m.mu.
func (m *Manager) armIdle(id string, h *host) {
	if h.idle != nil {
		h.idle.Stop()
	}
	h.idle = time.AfterFunc(hostIdle, func() {
		m.mu.Lock()
		_, running := m.turns[id]
		if m.hosts[id] != h || running || m.switching[id] {
			m.mu.Unlock()
			return
		}
		delete(m.hosts, id)
		m.mu.Unlock()
		h.stop()
		if h.projectID != "" {
			stopCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := m.runtime.StopSession(stopCtx, h.projectID, id); err != nil {
				m.logger.Warnw("stop idle session container", "session", id, "project", h.projectID, "error", err)
			}
		}
	})
}

// holdHost stops h's idle timer while an operation uses it. Callers hold m.mu.
func (m *Manager) holdHost(h *host) {
	if h != nil && h.idle != nil {
		h.idle.Stop()
	}
}

// dropHost forgets the session's host and returns it for the caller to stop
// outside m.mu.
func (m *Manager) dropHost(id string) *host {
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.hosts[id]
	delete(m.hosts, id)
	if h != nil && h.idle != nil {
		h.idle.Stop()
	}
	return h
}

// setModel switches a live host's model, or stops the host when it cannot,
// so the next turn starts the harness with the new launch.
func (m *Manager) setModel(id string, h *host, launch protocol.StartRequest) {
	reply := make(chan protocol.Event, 1)
	h.setSink(func(e protocol.Event) {
		if e.Type == protocol.EventModelSet {
			select {
			case reply <- e:
			default:
			}
		}
	})
	defer h.setSink(nil)
	ok := false
	if h.send(protocol.Command{Type: protocol.CommandSetModel, Model: launch.Model}) == nil {
		select {
		case e := <-reply:
			ok = e.Error == "" && e.Model == launch.Model
			if !ok {
				m.logger.Warnw("switch session model; restarting the harness", "session", id, "error", e.Error)
			}
		case <-h.done:
		case <-time.After(setModelTimeout):
		}
	}
	if ok {
		m.mu.Lock()
		h.launch = launch
		m.mu.Unlock()
		return
	}
	if dropped := m.dropHostIf(id, h); dropped {
		h.stop()
	}
}

// dropHostIf forgets h if it is still the session's host.
func (m *Manager) dropHostIf(id string, h *host) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hosts[id] != h {
		return false
	}
	delete(m.hosts, id)
	if h.idle != nil {
		h.idle.Stop()
	}
	return true
}

// Live reports whether the session's sandbox is up with its harness attached.
// An idle timeout stops the container; the next turn starts it again.
func (m *Manager) Live(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.liveHost(id) != nil
}

// Package claude signs in to Claude plans with the unmodified Claude Code CLI.
//
// It runs `claude auth login` in a sandbox container and passes the one-time
// code from claude.ai to the CLI. Mobius never reads, stores or sends the
// credentials: the CLI keeps them in the connection's login directory, and
// success is the CLI's exit code plus `claude auth status`.
package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
)

const (
	maxOutputBytes = 64 << 10
	maxCodeBytes   = 4096
	// runtimeID is the sandbox user when the server itself runs as root.
	runtimeID = 10001
)

// Exec runs argv in a login container.
type Exec = func(ctx context.Context, argv []string, stdin io.Reader, stdout io.Writer) (exitCode int, err error)

// Sandbox starts a short-lived container with a login directory mounted at
// target, calls use, and removes the container.
type Sandbox interface {
	RunLogin(ctx context.Context, dir string, use func(exec Exec, target string) error) error
}

// CLI implements llm.ClaudeCLI. Login directories are root/<owner>/<connection>.
type CLI struct {
	root    string
	sandbox Sandbox
	// Program returns the path of the CLI in the container, which stays
	// installed until release is called. Nil means the one on PATH.
	Program func() (path string, release func())
}

var _ llm.ClaudeCLI = (*CLI)(nil)

func New(root string, sandbox Sandbox) *CLI { return &CLI{root: root, sandbox: sandbox} }

func (c *CLI) path(owner uuid.UUID, id string) (string, error) {
	if owner == uuid.Nil || !llm.ValidID(id) {
		return "", llm.ErrInvalidConnection
	}
	return filepath.Join(c.root, owner.String(), id), nil
}

func (c *CLI) LoginDir(owner uuid.UUID, id string) (string, error) {
	dir, err := c.path(owner, id)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", fmt.Errorf("create Claude login directory: %w", err)
	}
	if err := os.Mkdir(dir, 0o700); errors.Is(err, os.ErrExist) {
		return dir, nil
	} else if err != nil {
		return "", fmt.Errorf("create Claude login directory: %w", err)
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(dir, runtimeID, runtimeID); err != nil {
			return "", fmt.Errorf("assign Claude login directory: %w", err)
		}
	}
	return dir, nil
}

func (c *CLI) Remove(owner uuid.UUID, id string) error {
	dir, err := c.path(owner, id)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

func (c *CLI) SignIn(ctx context.Context, owner uuid.UUID, id string, prompt llm.CodePrompt) error {
	return c.run(ctx, owner, id, func(run command) error {
		if err := login(ctx, run, prompt); err != nil {
			return err
		}
		var status bytes.Buffer
		code, err := run(ctx, nil, &status, "auth", "status", "--json")
		if err != nil {
			return err
		}
		var account struct {
			LoggedIn   bool   `json:"loggedIn"`
			AuthMethod string `json:"authMethod"`
		}
		if code != 0 || json.Unmarshal(status.Bytes(), &account) != nil || !account.LoggedIn || account.AuthMethod != "claude.ai" {
			return llm.ErrClaudeSignInFailed
		}
		return nil
	})
}

func (c *CLI) SignOut(ctx context.Context, owner uuid.UUID, id string) error {
	return c.run(ctx, owner, id, func(run command) error {
		code, err := run(ctx, nil, io.Discard, "auth", "logout")
		if err == nil && code != 0 {
			err = errors.New("Claude Code could not sign out")
		}
		return err
	})
}

// command runs the CLI with args against the connection's login directory.
type command func(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) (int, error)

func (c *CLI) run(ctx context.Context, owner uuid.UUID, id string, use func(command) error) error {
	dir, err := c.LoginDir(owner, id)
	if err != nil {
		return err
	}
	return c.sandbox.RunLogin(ctx, dir, func(exec Exec, target string) error {
		program := "claude"
		if c.Program != nil {
			path, release := c.Program()
			defer release()
			program = path
		}
		// Only the credentials go in the login directory; the CLI's other
		// state is lost with the container.
		env := []string{
			"env", "HOME=/tmp", "CLAUDE_CONFIG_DIR=/tmp/claude", "CLAUDE_SECURESTORAGE_CONFIG_DIR=" + target,
			"BROWSER=true", "DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1", program,
		}
		return use(func(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) (int, error) {
			return exec(ctx, append(env[:len(env):len(env)], args...), stdin, stdout)
		})
	})
}

// login runs `claude auth login` until it exits, prompting for the code once
// the CLI prints its link.
func login(ctx context.Context, run command, prompt llm.CodePrompt) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stdin, input := io.Pipe()
	defer stdin.Close()
	output := &linkScanner{found: make(chan string, 1)}

	type result struct {
		code int
		err  error
	}
	exited := make(chan result, 1)
	go func() {
		code, err := run(ctx, stdin, output, "auth", "login", "--claudeai")
		exited <- result{code, err}
	}()
	finish := func(r result) error {
		if r.err != nil {
			return r.err
		}
		if r.code != 0 {
			return llm.ErrClaudeSignInFailed
		}
		return nil
	}

	var link string
	select {
	case link = <-output.found:
	case r := <-exited:
		return errors.Join(llm.ErrClaudeSignInFailed, finish(r))
	}

	// The CLI can stop while it waits for the code, so the prompt must too.
	prompting, stopPrompt := context.WithCancel(ctx)
	defer stopPrompt()
	type answer struct {
		code string
		err  error
	}
	answered := make(chan answer, 1)
	go func() {
		code, err := prompt(prompting, link)
		answered <- answer{code, err}
	}()
	select {
	case r := <-exited:
		return errors.Join(llm.ErrClaudeSignInFailed, finish(r))
	case a := <-answered:
		if a.err != nil {
			return a.err
		}
		if !ValidCode(a.code) {
			return llm.ErrClaudeSignInFailed
		}
		// Keep stdin open: the CLI treats EOF as a cancelled sign-in. The
		// write must not outlive a CLI that stopped reading.
		go func() { _, _ = io.WriteString(input, a.code+"\n") }()
	}
	return finish(<-exited)
}

// ValidCode reports whether code could be a one-time code from claude.ai.
func ValidCode(code string) bool {
	return code != "" && len(code) <= maxCodeBytes && strings.IndexFunc(code, func(r rune) bool {
		return r < '!' || r > '~'
	}) == -1
}

var (
	ansiEscape = regexp.MustCompile(`\x1b(?:\][^\x07\x1b]*(?:\x07|\x1b\\)|\[[0-9;?]*[ -/]*[@-~])`)
	// The link must be followed by whitespace, so a partial write never
	// yields a shortened one.
	httpsLink = regexp.MustCompile(`(https://\S+)\s`)
)

// linkScanner reports the first sign-in link in the CLI's output.
type linkScanner struct {
	mu     sync.Mutex
	buffer []byte
	done   bool
	found  chan string
}

func (s *linkScanner) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return len(p), nil
	}
	s.buffer = append(s.buffer, p[:min(len(p), maxOutputBytes-len(s.buffer))]...)
	for _, match := range httpsLink.FindAllSubmatch(ansiEscape.ReplaceAll(s.buffer, nil), -1) {
		if link := string(match[1]); validLink(link) {
			s.done, s.buffer = true, nil
			s.found <- link
			break
		}
	}
	return len(p), nil
}

// validLink accepts only HTTPS pages on Anthropic's sign-in hosts.
func validLink(link string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	for _, domain := range []string{"claude.ai", "claude.com", "anthropic.com"} {
		if u.Host == domain || strings.HasSuffix(u.Host, "."+domain) {
			return true
		}
	}
	return false
}

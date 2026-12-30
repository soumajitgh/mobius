// Package clilogin holds what the sign-ins of provider CLIs share: a login
// directory per connection, a container to run the CLI in, and the exchange of
// the CLI's sign-in link for the one-time code its page shows.
package clilogin

import (
	"context"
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
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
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

// Runner runs a CLI against the login directories root/<owner>/<connection>.
type Runner struct {
	root    string
	sandbox Sandbox
	name    string
	// Program returns the path of the CLI in the container, which stays
	// installed until release is called. Nil means the one on PATH.
	Program func() (path string, release func())
}

// New returns a runner for the CLI that is called name on PATH.
func New(root string, sandbox Sandbox, name string) Runner {
	return Runner{root: root, sandbox: sandbox, name: name}
}

func (r *Runner) path(owner uuid.UUID, id string) (string, error) {
	if owner == uuid.Nil || !llm.ValidID(id) {
		return "", llm.ErrInvalidConnection
	}
	return filepath.Join(r.root, owner.String(), id), nil
}

// LoginDir returns the connection's login directory, creating it if needed.
func (r *Runner) LoginDir(owner uuid.UUID, id string) (string, error) {
	dir, err := r.path(owner, id)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", fmt.Errorf("create %s login directory: %w", r.name, err)
	}
	if err := os.Mkdir(dir, 0o700); errors.Is(err, os.ErrExist) {
		return dir, nil
	} else if err != nil {
		return "", fmt.Errorf("create %s login directory: %w", r.name, err)
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(dir, runtimeID, runtimeID); err != nil {
			return "", fmt.Errorf("assign %s login directory: %w", r.name, err)
		}
	}
	return dir, nil
}

// Remove deletes the connection's login directory.
func (r *Runner) Remove(owner uuid.UUID, id string) error {
	dir, err := r.path(owner, id)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Run calls use with a login container for the connection and the path of the
// CLI in it. Only what is written to target outlives the container.
func (r *Runner) Run(ctx context.Context, owner uuid.UUID, id string, use func(exec Exec, program, target string) error) error {
	dir, err := r.LoginDir(owner, id)
	if err != nil {
		return err
	}
	return r.sandbox.RunLogin(ctx, dir, func(exec Exec, target string) error {
		program := r.name
		if r.Program != nil {
			path, release := r.Program()
			defer release()
			program = path
		}
		return use(exec, program, target)
	})
}

// SignIn runs a CLI's sign-in command until it exits, prompting for the code
// once the CLI prints an HTTPS link to one of domains or their subdomains.
func SignIn(ctx context.Context, exec Exec, argv, domains []string, prompt llm.CodePrompt) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stdin, input := io.Pipe()
	defer stdin.Close()
	output := &linkScanner{domains: domains, found: make(chan string, 1)}

	type result struct {
		code int
		err  error
	}
	exited := make(chan result, 1)
	go func() {
		code, err := exec(ctx, argv, stdin, output)
		exited <- result{code, err}
	}()
	finish := func(r result) error {
		if r.err != nil {
			return r.err
		}
		if r.code != 0 {
			return llm.ErrCLISignInFailed
		}
		return nil
	}

	var link string
	select {
	case link = <-output.found:
	case r := <-exited:
		return errors.Join(llm.ErrCLISignInFailed, finish(r))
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
		return errors.Join(llm.ErrCLISignInFailed, finish(r))
	case a := <-answered:
		if a.err != nil {
			return a.err
		}
		if !validCode(a.code) {
			return llm.ErrCLISignInFailed
		}
		// Keep stdin open: the CLI treats EOF as a cancelled sign-in. The
		// write must not outlive a CLI that stopped reading.
		go func() { _, _ = io.WriteString(input, a.code+"\n") }()
	}
	return finish(<-exited)
}

// validCode reports whether code could be a one-time code from a sign-in page,
// or the address of the page that shows it.
func validCode(code string) bool {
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
	domains []string
	mu      sync.Mutex
	buffer  []byte
	done    bool
	found   chan string
}

func (s *linkScanner) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return len(p), nil
	}
	s.buffer = append(s.buffer, p[:min(len(p), maxOutputBytes-len(s.buffer))]...)
	for _, match := range httpsLink.FindAllSubmatch(ansiEscape.ReplaceAll(s.buffer, nil), -1) {
		if link := string(match[1]); validLink(link, s.domains) {
			s.done, s.buffer = true, nil
			s.found <- link
			break
		}
	}
	return len(p), nil
}

// validLink accepts only HTTPS pages on domains and their subdomains.
func validLink(link string, domains []string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	for _, domain := range domains {
		if u.Host == domain || strings.HasSuffix(u.Host, "."+domain) {
			return true
		}
	}
	return false
}

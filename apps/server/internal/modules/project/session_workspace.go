package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/gitprovider"
	"golang.org/x/sys/unix"
)

// PrepareSessionWorkspace clones the project's repository for one session,
// on the session's own branch, and creates its state directory, with the home
// directory inside it, and the project's tool cache. A project
// without a repository gets an empty one. It does nothing when the session
// already has a clone, so a session keeps its work across restarts.
//
// Git runs with fixed arguments, an empty configuration and disabled hooks.
// credentials, when set, is asked for Git credentials only when a clone is
// needed. Credentials add an authorization header only for requests under the
// repository URL, and are not stored in the clone.
func (w Workspace) PrepareSessionWorkspace(ctx context.Context, p Project, sessionID, branch string, credentials func(context.Context) (*gitprovider.HTTPAuth, error)) error {
	if err := checkID(p.ID); err != nil {
		return err
	}
	if err := checkID(sessionID); err != nil {
		return err
	}
	if branch == "" {
		return fmt.Errorf("%w: session branch is required", ErrInvalid)
	}
	if exists, err := w.Exists(p.ID); err != nil || !exists {
		return errors.New("project workspace unavailable")
	}
	sessionRoot := w.SessionRoot(p.ID, sessionID)
	wsDir := w.SessionWorkspace(p.ID, sessionID)
	stateDir := w.SessionState(p.ID, sessionID)
	if err := os.MkdirAll(filepath.Join(stateDir, "home"), 0o700); err != nil {
		return fmt.Errorf("create session state directory: %w", err)
	}
	if err := w.RuntimeOwnership(p.ID, stateDir); err != nil {
		return err
	}
	if err := w.PrepareToolCache(p.ID); err != nil {
		return err
	}
	if info, err := os.Lstat(filepath.Join(wsDir, ".git")); err == nil && info.IsDir() {
		return nil
	}
	if entries, err := os.ReadDir(wsDir); err == nil && len(entries) > 0 {
		return fmt.Errorf("session workspace %s exists without a git repository", wsDir)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	env := []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=https", "GIT_TERMINAL_PROMPT=0", "GIT_TEMPLATE_DIR="}
	if p.RepositoryURL != "" {
		u, err := url.Parse(p.RepositoryURL)
		if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("sessions clone only credential-free HTTPS Git URLs")
		}
		var auth *gitprovider.HTTPAuth
		if credentials != nil {
			if auth, err = credentials(ctx); err != nil {
				return err
			}
		}
		if auth != nil {
			if auth.URL != p.RepositoryURL || auth.Header == "" {
				return errors.New("repository credentials do not match the project repository")
			}
			env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http."+auth.URL+".extraHeader", "GIT_CONFIG_VALUE_0="+auth.Header)
		}
	}
	git := func(dir string, args ...string) error {
		full := append([]string{"-c", "safe.directory=*", "-c", "core.hooksPath=/dev/null", "-c", "credential.helper=", "-c", "http.followRedirects=false"}, args...)
		cmd := exec.CommandContext(ctx, "git", full...)
		cmd.Dir = dir
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git %s: %s", args[0], lastLine(stderr.String(), err))
		}
		return nil
	}

	stage, err := os.MkdirTemp(sessionRoot, ".clone-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if p.RepositoryURL == "" {
		err = git(stage, "init", "-b", branch)
	} else {
		args := []string{"clone", "--single-branch"}
		if p.DefaultBranch != "" {
			args = append(args, "--branch", p.DefaultBranch)
		}
		if err = git(stage, append(args, "--", p.RepositoryURL, ".")...); err == nil {
			// An empty repository has no commit to branch from: name the
			// unborn branch instead.
			if git(stage, "rev-parse", "--verify", "--quiet", "HEAD^{commit}") == nil {
				err = git(stage, "checkout", "-b", branch)
			} else {
				err = git(stage, "symbolic-ref", "HEAD", "refs/heads/"+branch)
			}
		}
	}
	if err != nil {
		return err
	}
	if err := w.RuntimeOwnership(p.ID, stage); err != nil {
		return err
	}
	_ = os.Remove(wsDir)
	if err := unix.Rename(stage, wsDir); err != nil {
		return fmt.Errorf("install session workspace: %w", err)
	}
	return nil
}

// lastLine is the last line Git printed, such as "fatal: repository not
// found", or the process error when it printed nothing.
func lastLine(stderr string, err error) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if line := strings.TrimSpace(lines[len(lines)-1]); line != "" {
		return line
	}
	return err.Error()
}

// RemoveSessionWorkspace deletes a session's clone and state directory.
func (w Workspace) RemoveSessionWorkspace(projectID, sessionID string) error {
	root := w.SessionRoot(projectID, sessionID)
	if root == "" {
		return ErrInvalid
	}
	return os.RemoveAll(root)
}

// PrepareToolCache creates the project's tool cache, which every session of
// the project mounts, if it does not exist. Only a new cache changes owner:
// an existing one holds toolchains the runtime installed as itself.
func (w Workspace) PrepareToolCache(id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	tools := w.ProjectTools(id)
	if err := os.Mkdir(tools, 0o700); errors.Is(err, fs.ErrExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("create project tool cache: %w", err)
	}
	return w.RuntimeOwnership(id, tools)
}

// RuntimeOwnership is used only for newly created trees. A root-run native
// server gives its runtime the same non-root identity as the project
// directory.
func (w Workspace) RuntimeOwnership(id, path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	info, err := os.Stat(w.ProjectRoot(id))
	if err != nil {
		return err
	}
	owner := info.Sys().(*syscall.Stat_t)
	uid, gid := int(owner.Uid), int(owner.Gid)
	if uid == 0 {
		uid = 10001
	}
	if gid == 0 {
		gid = 10001
	}
	return filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, uid, gid)
	})
}

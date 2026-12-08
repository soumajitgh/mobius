package project

import (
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

	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"golang.org/x/sys/unix"
)

// PrepareRepository installs a complete checkout atomically and preserves user work on retry.
// Git runs with fixed arguments, an empty configuration and disabled hooks.
// Auth, when present, adds an authorization header only for requests under its repository URL.
func (w Workspace) PrepareRepository(ctx context.Context, p Project, auth *gitprovider.HTTPAuth) (string, error) {
	if err := p.validate(); err != nil {
		return "", err
	}
	exists, err := w.Exists(p.ID)
	if err != nil || !exists {
		return "", errors.New("project workspace unavailable")
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=https", "GIT_TERMINAL_PROMPT=0", "GIT_TEMPLATE_DIR="}
	if p.RepositoryURL != "" {
		u, err := url.Parse(p.RepositoryURL)
		if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", errors.New("provisioning requires a credential-free HTTPS Git URL")
		}
		if auth != nil {
			if auth.URL != p.RepositoryURL || auth.Header == "" {
				return "", errors.New("repository credentials do not match the project repository")
			}
			env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http."+auth.URL+".extraHeader", "GIT_CONFIG_VALUE_0="+auth.Header)
		}
	} else if auth != nil {
		return "", errors.New("repository credentials require a repository URL")
	}
	git := func(dir string, args ...string) (string, error) {
		args = append([]string{"-c", "safe.directory=" + dir, "-c", "core.hooksPath=/dev/null", "-c", "credential.helper=", "-c", "http.followRedirects=false"}, args...)
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = env
		b, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("repository git operation: %w", err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	dest := w.RepositoryPath(p.ID)
	entries, err := os.ReadDir(dest)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		// A sibling staging directory is on the same filesystem as the final checkout.
		parent := filepath.Join(w.ProjectRoot(p.ID), "data", "builder")
		if err := os.MkdirAll(parent, 0700); err != nil {
			return "", err
		}
		stage, err := os.MkdirTemp(parent, "run-clone-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(stage)
		if p.RepositoryURL == "" {
			branch := p.DefaultBranch
			if branch == "" {
				branch = "main"
			}
			_, err = git(stage, "init", "-b", branch)
		} else {
			args := []string{"clone", "--single-branch"}
			if p.DefaultBranch != "" {
				args = append(args, "--branch", p.DefaultBranch)
			}
			_, err = git(stage, append(args, "--", p.RepositoryURL, ".")...)
		}
		if err != nil {
			return "", err
		}
		// POSIX rename replaces the initial empty directory and refuses a non-empty one.
		if err = w.RuntimeOwnership(p.ID, stage); err != nil {
			return "", err
		}
		if err = unix.Rename(stage, dest); err != nil {
			return "", err
		}
	}
	info, err := os.Lstat(filepath.Join(dest, ".git"))
	if err != nil || !info.IsDir() {
		return "", errors.New("existing workspace is not a managed checkout")
	}
	// Never interpret repository-supplied Git configuration as commands on the host.
	if p.RepositoryURL != "" {
		origin, err := git(dest, "config", "--local", "--get", "remote.origin.url")
		if err != nil || origin != p.RepositoryURL {
			return "", errors.New("checkout origin differs from project repository")
		}
	}
	if p.DefaultBranch != "" {
		branch, err := git(dest, "symbolic-ref", "--short", "HEAD")
		if err != nil || branch != p.DefaultBranch {
			return "", errors.New("checkout branch differs from requested branch")
		}
	}
	commit, err := git(dest, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		refs, e := git(dest, "for-each-ref", "--count=1")
		if e == nil && refs == "" {
			return "", nil
		}
	}
	return commit, err
}

// Snapshot checks out only objects reachable from the chosen commit. A separate
// Git directory prevents source-local hooks, filters and config from executing.
func (w Workspace) Snapshot(ctx context.Context, id, commit, dest string) error {
	if commit == "" {
		return nil
	}
	private, err := os.MkdirTemp(filepath.Dir(dest), ".index-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(private)
	env := []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TEMPLATE_DIR=", "GIT_LFS_SKIP_SMUDGE=1"}
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dest
		cmd.Env = env
		return cmd.Run()
	}
	if err := run("init", "--bare", private); err != nil {
		return err
	}
	env = append(env, "GIT_DIR="+private, "GIT_WORK_TREE="+dest, "GIT_OBJECT_DIRECTORY="+filepath.Join(w.RepositoryPath(id), ".git", "objects"))
	return run("-c", "core.hooksPath=/dev/null", "read-tree", "--reset", "-u", commit)
}

// RuntimeOwnership is used only for newly created trees. A root-run native
// server gives its runtime the same non-root identity as the workspace mount.
func (w Workspace) RuntimeOwnership(id, path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	info, err := os.Stat(w.WorkspacePath(id))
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

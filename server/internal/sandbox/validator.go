package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type probe struct {
	Contains            string
	Name, Dir, Expected string
	Args                []string
	Advisory            bool
}
type result struct {
	Name, Dir, Expected, Output string
	Exit                        int
	Advisory                    bool
}

func projectChecks(root string) ([]probe, error) {
	var checks []probe
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "vendor", "node_modules", ".venv", "target":
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		dir, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		add := func(name string, advisory bool, args ...string) {
			checks = append(checks, probe{Name: name, Dir: filepath.Join("repository", dir), Expected: "command succeeds under the runtime user", Args: args, Advisory: advisory})
		}
		switch entry.Name() {
		case "go.mod":
			add("Go toolchain", false, "go", "version")
			add("Go dependencies", false, "go", "mod", "download")
			add("Go build", true, "go", "build", "./...")
			add("Go tests", true, "go", "test", "./...")
		case "package.json":
			add("Node.js", false, "node", "--version")
		case "pnpm-lock.yaml":
			add("pnpm", false, "pnpm", "--version")
			add("pnpm dependencies", false, "pnpm", "install", "--frozen-lockfile", "--ignore-scripts")
		case "package-lock.json":
			add("npm", false, "npm", "--version")
			add("npm dependencies", false, "npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund")
		case "yarn.lock":
			add("Yarn", false, "yarn", "--version")
		case "pyproject.toml", "requirements.txt":
			add("Python", false, "python3", "--version")
		case "pom.xml", "build.gradle", "build.gradle.kts":
			add("Java compiler", false, "javac", "-version")
		case "Cargo.toml":
			add("Rust compiler", false, "rustc", "--version")
			add("Cargo", false, "cargo", "--version")
		}
		return nil
	})
	return checks, err
}

type boundedOutput struct{ bytes.Buffer }

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if left := 4096 - b.Len(); left > 0 {
		b.Buffer.Write(p[:min(left, n)])
	}
	return n, nil
}
func (m *Lifecycle) probe(ctx context.Context, id string, p probe) (result, error) {
	var out boundedOutput
	argv := append([]string{"/bin/sh", "-c", `cd -- "$1" && shift && exec "$@"`, "probe", "/workspace/" + p.Dir}, p.Args...)
	exit, err := m.engine.Exec(ctx, id, argv, &out, &out)
	return result{p.Name, p.Dir, p.Expected, out.String(), exit, p.Advisory}, err
}
func (m *Lifecycle) waitRunner(ctx context.Context, id, action string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for {
		r, err := m.probe(ctx, id, probe{Args: []string{"/mobius-runner", action}})
		if err == nil && r.Exit == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s readiness: %w", action, ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}
func (m *Lifecycle) validate(ctx context.Context, s *Sandbox, image, work, checksum string, checks []probe) (results []result, err error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	spec := m.spec(s)
	spec.Name = "mobius-validate-" + s.ProjectID
	spec.ImageID = image
	spec.Labels[resourceLabel] = "validator"
	spec.Workspace = work
	if err = m.engine.Create(ctx, spec); err != nil {
		return nil, err
	}
	c, err := m.find(ctx, spec)
	if err != nil || c.ID == "" {
		return nil, errors.Join(err, errors.New("validation container missing"))
	}
	defer func() { err = errors.Join(err, m.discard(c.ID)) }()
	if err = m.engine.Verify(ctx, c.ID, spec); err != nil {
		return nil, err
	}
	if err = m.engine.Start(ctx, c.ID); err != nil {
		return nil, err
	}
	if err = m.waitRunner(ctx, c.ID, "healthcheck"); err != nil {
		return nil, err
	}
	digest, err := m.probe(ctx, c.ID, probe{Name: "runner checksum", Expected: checksum, Args: []string{"sha256sum", "/mobius-runner"}})
	if err != nil || digest.Exit != 0 || strings.TrimSpace(digest.Output) != checksum+"  /mobius-runner" {
		return nil, errors.New("candidate runner checksum mismatch")
	}
	results = append(results, digest)
	negative, err := m.probe(ctx, c.ID, probe{Args: []string{"sh", "-c", "exit 23"}})
	if err != nil || negative.Exit != 23 {
		return nil, errors.New("candidate failed exit-code probe")
	}
	infra := probe{Name: "runtime permissions, shell and Git", Expected: "non-root, writable workspace, Git operational", Args: []string{"sh", "-ec", `test "$(id -u)" -ne 0 && git --version && stamp=$(mktemp .mobius-test.XXXXXX) && rm "$stamp" && printf mobius-ok`}}
	r, err := m.probe(ctx, c.ID, infra)
	if err != nil || r.Exit != 0 || !strings.HasSuffix(r.Output, "mobius-ok") {
		return nil, errors.New("candidate failed runtime infrastructure probe")
	}
	results = append(results, r)
	for _, p := range checks {
		r, err = m.probe(ctx, c.ID, p)
		if err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				r.Exit = 124
				r.Output = "validation round timed out"
				r.Advisory = false
				return append(results, r), nil
			}
			return nil, err
		}
		if r.Exit == 0 && p.Contains != "" && !strings.Contains(r.Output, p.Contains) {
			r.Exit = 1
			r.Output += "\nExpected text missing from output"
		}
		results = append(results, r)
	}
	return results, nil
}
func (m *Lifecycle) discard(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return m.engine.Discard(ctx, id)
}
func makeDir(parent, name string) (string, error) {
	path := filepath.Join(parent, name)
	return path, os.Mkdir(path, 0700)
}

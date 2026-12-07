package environment

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/runner"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type check struct{ command, expected string }

var checks = map[string]check{
	"java-21": {`set -eu
javac -version | grep -Eq '^javac 21([.+-]|$)'
d=$(mktemp -d); cd "$d"
printf '%s\n' 'class Probe { public static void main(String[] a) { if (Runtime.version().feature() == 21) System.out.print(a[0]); } }' > Probe.java
javac Probe.java
java Probe MOBIUS_CHALLENGE`, "MOBIUS_CHALLENGE"},
	"maven": {`set -eu
d=$(mktemp -d); cd "$d"
printf '%s\n' '<project><modelVersion>4.0.0</modelVersion><groupId>mobius</groupId><artifactId>probe</artifactId><version>1</version><packaging>pom</packaging></project>' > pom.xml
mvn --offline --batch-mode package >&2
printf '%s' MOBIUS_CHALLENGE`, "MOBIUS_CHALLENGE"},
	"postgresql-client": {`set -eu
psql --version | grep -E '^psql .*PostgreSQL' >&2
pg_isready --version >&2
printf '%s' MOBIUS_CHALLENGE`, "MOBIUS_CHALLENGE"},
	"git": {`set -eu
d=$(mktemp -d); git init -q "$d"; git -C "$d" rev-parse --is-inside-work-tree | grep -qx true
printf '%s' MOBIUS_CHALLENGE`, "MOBIUS_CHALLENGE"},
}

type observation struct {
	Check    string `json:"check"`
	Passed   bool   `json:"passed"`
	Expected string `json:"expected"`
	Observed string `json:"observed"`
	Exit     int    `json:"exit_code"`
	Round    int    `json:"round"`
}

var sensitive = regexp.MustCompile(`(?i)(-----BEGIN [^\n]*PRIVATE KEY-----[\s\S]*|(?:bearer\s+|(?:token|password|secret|api[_-]?key)\s*[=:]\s*|sk-)[^\s;]+|[a-z]+://[^/\s:@]+:[^/\s@]+@)`)

func redact(s string) string {
	s = sensitive.ReplaceAllString(s, "[redacted]")
	if len(s) > 2048 {
		s = s[:2048] + "…"
	}
	return strings.ToValidUTF8(s, "?")
}

func (m *Manager) validate(ctx context.Context, v Version, image string, requirements []string) (failures []observation, err error) {
	id, err := m.docker.Temporary(ctx, v.ID, image, false)
	if err != nil {
		return nil, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if e := m.docker.Discard(cleanup, id); err == nil && e != nil {
			err = e
		}
	}()
	if err = m.docker.VerifyTemporary(ctx, id, v.ID, image, v.Checksum, false); err != nil {
		return nil, err
	}
	if err = m.docker.Start(ctx, id); err != nil {
		return nil, err
	}
	// The runner's listener can become ready just after Docker reports started.
	startup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		r, e := m.docker.Operation(startup, id, runner.Operation{Tool: "health", Seconds: 2})
		if e == nil && r.Output == "ok" {
			break
		}
		select {
		case <-startup.Done():
			return nil, fmt.Errorf("runner startup or handshake failed: %w", startup.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if err = m.Store.Log(ctx, v.ID, "validation", fmt.Sprintf("round %d: isolation, runner checksum, startup and handshake passed", v.Round)); err != nil {
		return nil, err
	}
	challenge := uuid.NewString()
	run := func(name string, c check) error {
		command := strings.ReplaceAll(c.command, "MOBIUS_CHALLENGE", challenge)
		result, err := m.operation(ctx, id, runner.Operation{Tool: "execute_command", Command: command})
		if err != nil {
			return err
		}
		want := strings.ReplaceAll(c.expected, "MOBIUS_CHALLENGE", challenge)
		lines := strings.Split(strings.TrimSpace(result.Output), "\n")
		pass := result.ExitCode == 0 && strings.TrimSpace(lines[len(lines)-1]) == want
		observed := strings.ReplaceAll(strings.TrimSpace(result.Output+"\n"+result.Stderr), challenge, "<challenge>")
		o := observation{name, pass, "exit 0 and expected output", redact(observed), result.ExitCode, v.Round}
		data, _ := json.Marshal(o)
		if err = m.Store.Log(ctx, v.ID, "validation", string(data)); err != nil {
			return err
		}
		if !pass {
			failures = append(failures, o)
		}
		return nil
	}
	if err = run("user-workspace-command", check{`set -eu; test "$(id -u)" -ne 0; test "$(id -un)" = mobius; test "$PWD" = /workspace; f=$(mktemp -p .); printf '%s' MOBIUS_CHALLENGE > "$f"; cat "$f"; rm "$f"`, "MOBIUS_CHALLENGE"}); err != nil {
		return nil, err
	}
	if err = run("git", checks["git"]); err != nil {
		return nil, err
	}
	for _, name := range requirements {
		if name == "git" {
			continue
		}
		if err = run(name, checks[name]); err != nil {
			return nil, err
		}
	}
	return failures, nil
}

// Strip random fixture paths and timing data before comparing failures. Distinct
// compiler/installer messages with the same exit code still get a repair round.
var variableDiagnostic = regexp.MustCompile(`/tmp/[^/[:space:]]+|[0-9]{4}-[0-9]{2}-[0-9]{2}T[^[:space:]]+|[0-9]+(\.[0-9]+)? (ms|s)(\s|$)`)

func signature(f []observation) string {
	var b strings.Builder
	for _, o := range f {
		b.WriteString(o.Check)
		b.WriteString(":")
		b.WriteString(strconv.Itoa(o.Exit))
		reason := sha256.Sum256([]byte(variableDiagnostic.ReplaceAllString(o.Observed, "*")))
		fmt.Fprintf(&b, "/%x|", reason[:4])
	}
	return b.String()
}

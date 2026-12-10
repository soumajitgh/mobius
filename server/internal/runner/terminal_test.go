package runner

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

// lockedBuffer collects a terminal's output and titles across goroutines.
type lockedBuffer struct {
	mu      sync.Mutex
	pending []byte
	out     strings.Builder
	titles  []string
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending = append(b.pending, p...)
	for {
		r := bytes.NewReader(b.pending)
		kind, payload, err := protocol.ReadTerminalFrame(r)
		if err != nil {
			return len(p), nil
		}
		b.pending = b.pending[len(b.pending)-r.Len():]
		switch kind {
		case protocol.TerminalOutput:
			b.out.Write(payload)
		case protocol.TerminalTitle:
			b.titles = append(b.titles, string(payload))
		}
	}
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.out.String()
}

func (b *lockedBuffer) Titles() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.titles)
}

func startTerminal(t *testing.T) (*io.PipeWriter, *lockedBuffer, chan int) {
	t.Helper()
	in, write := io.Pipe()
	out := &lockedBuffer{}
	done := make(chan int, 1)
	dir := t.TempDir()
	go func() {
		code, err := Terminal(t.Context(), in, out, TerminalOptions{Dir: dir, Shell: []string{"sh"}})
		if err != nil {
			t.Error(err)
		}
		done <- code
	}()
	return write, out, done
}

func send(t *testing.T, w io.Writer, kind byte, payload []byte) {
	t.Helper()
	if err := protocol.WriteTerminalFrame(w, kind, payload); err != nil {
		t.Fatal(err)
	}
}

func waitOutput(t *testing.T, out *lockedBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("output never showed %q:\n%s", want, out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTerminalRunsAShell(t *testing.T) {
	w, out, done := startTerminal(t)
	send(t, w, protocol.TerminalResize, protocol.ResizePayload(100, 40))
	send(t, w, protocol.TerminalInput, []byte("echo \"term=$TERM size=$(stty size) sum=$((1+2))\"\n"))
	waitOutput(t, out, "term=xterm-256color size=40 100 sum=3")
	send(t, w, protocol.TerminalInput, []byte("exit 3\n"))
	select {
	case code := <-done:
		if code != 3 {
			t.Fatalf("exit code = %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the shell did not exit")
	}
}

func TestTerminalHangsUpWhenInputCloses(t *testing.T) {
	w, out, done := startTerminal(t)
	send(t, w, protocol.TerminalInput, []byte("echo ready\n"))
	waitOutput(t, out, "ready")
	_ = w.Close()
	select {
	case <-done:
	case <-time.After(hangupGrace + 3*time.Second):
		t.Fatal("closing the input did not end the shell")
	}
}

func TestTerminalFrames(t *testing.T) {
	var b bytes.Buffer
	if err := protocol.WriteTerminalFrame(&b, protocol.TerminalInput, []byte("ls\n")); err != nil {
		t.Fatal(err)
	}
	kind, payload, err := protocol.ReadTerminalFrame(&b)
	if err != nil || kind != protocol.TerminalInput || string(payload) != "ls\n" {
		t.Fatalf("frame = %c %q %v", kind, payload, err)
	}
	if _, _, err := protocol.ReadTerminalFrame(&b); err != io.EOF {
		t.Fatalf("empty input = %v, want EOF", err)
	}
	if err := protocol.WriteTerminalFrame(&b, protocol.TerminalInput, make([]byte, protocol.MaxTerminalFrame+1)); err == nil {
		t.Fatal("wrote an oversized frame")
	}
	if _, _, ok := protocol.ParseResize(protocol.ResizePayload(0, 10)); ok {
		t.Fatal("accepted a zero-width terminal")
	}
}

func TestTerminalNamesTheForegroundProgram(t *testing.T) {
	w, out, _ := startTerminal(t)
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(out.Titles(), "sh") && !slices.Contains(out.Titles(), "bash") {
		if time.Now().After(deadline) {
			t.Fatalf("titles = %q", out.Titles())
		}
		time.Sleep(20 * time.Millisecond)
	}
	send(t, w, protocol.TerminalInput, []byte("sleep 2\n"))
	deadline = time.Now().Add(5 * time.Second)
	for !slices.Contains(out.Titles(), "sleep") {
		if time.Now().After(deadline) {
			t.Fatalf("titles = %q", out.Titles())
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = w.Close()
}

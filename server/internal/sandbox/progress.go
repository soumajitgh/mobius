package sandbox

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Provisioning steps, in the order a build passes through them.
const (
	StepPrepare = "prepare"
	StepClone   = "clone"
	StepBuild   = "build"
	StepPublish = "publish"
)

// Progress event states.
const (
	StateStarted   = "started"
	StateInfo      = "info"
	StateDone      = "done"
	StateFailed    = "failed"
	StateCancelled = "cancelled"
)

const (
	progressFile = "provisioning.jsonl"
	// A build writes at most this much progress so a noisy build cannot fill the disk.
	maxProgressBytes = 4 << 20
)

// ProgressEvent is one line of a build's progress log. The log restarts with
// each build, so it always describes the latest attempt.
type ProgressEvent struct {
	Time    time.Time `json:"time"`
	Step    string    `json:"step"`
	State   string    `json:"state"`
	Message string    `json:"message"`
	// Offset is the byte offset just past this event in the log.
	Offset int64 `json:"-"`
}

// progress appends redacted events to a project's progress log.
type progress struct {
	mu      sync.Mutex
	file    *os.File
	written int64
	secrets []string
	step    string
}

// startProgress truncates the project's progress log for a new build.
func (m *Lifecycle) startProgress(projectID string) (*progress, error) {
	dir := m.workspace.LogsPath(projectID)
	if dir == "" {
		return nil, ErrNotFound
	}
	file, err := os.OpenFile(filepath.Join(dir, progressFile), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	return &progress{file: file}, nil
}

func (p *progress) Close() error {
	if p == nil {
		return nil
	}
	return p.file.Close()
}

// redact hides credentials in every later event.
func (p *progress) redact(secrets ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range secrets {
		if s != "" {
			p.secrets = append(p.secrets, s)
		}
	}
}

func (p *progress) scrub(s string) string {
	for _, secret := range p.secrets {
		s = strings.ReplaceAll(s, secret, "[redacted]")
	}
	return s
}

func (p *progress) emit(e ProgressEvent) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if e.Step == "" {
		e.Step = p.step
	}
	if e.State == StateStarted {
		p.step = e.Step
	}
	e.Time = time.Now().UTC()
	e.Message = p.scrub(e.Message)
	line, err := json.Marshal(e)
	if err != nil || p.written < 0 {
		return
	}
	if p.written+int64(len(line))+1 > maxProgressBytes {
		line, _ = json.Marshal(ProgressEvent{Time: e.Time, Step: e.Step, State: StateInfo, Message: "Progress log limit reached; later events are omitted."})
		p.written = -1
	} else {
		p.written += int64(len(line)) + 1
	}
	// Progress is advisory: a write failure must not fail the build.
	_, _ = p.file.Write(append(line, '\n'))
}

func (p *progress) start(step string, message string) {
	p.emit(ProgressEvent{Step: step, State: StateStarted, Message: message})
}

func (p *progress) info(message string) {
	p.emit(ProgressEvent{State: StateInfo, Message: message})
}

func (p *progress) done(message string) {
	p.emit(ProgressEvent{State: StateDone, Message: message})
}

// Progress reads the latest build's progress log. A project that never
// started a build has no events.
func (m *Lifecycle) Progress(projectID string) ([]ProgressEvent, error) {
	return ReadProgress(m.workspace.LogsPath(projectID))
}

// ReadProgress parses the progress log in a project's logs directory.
func ReadProgress(logsDir string) ([]ProgressEvent, error) {
	if logsDir == "" {
		return nil, ErrNotFound
	}
	file, err := os.Open(filepath.Join(logsDir, progressFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	reader := bufio.NewReader(io.LimitReader(file, maxProgressBytes+64<<10))
	var events []ProgressEvent
	var offset int64
	for {
		line, err := reader.ReadBytes('\n')
		// A line without its newline is still being written.
		if errors.Is(err, io.EOF) {
			return events, nil
		}
		if err != nil {
			return events, err
		}
		offset += int64(len(line))
		var e ProgressEvent
		if json.Unmarshal(bytes.TrimSpace(line), &e) != nil {
			continue
		}
		e.Offset = offset
		events = append(events, e)
	}
}

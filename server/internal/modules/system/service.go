package system

import (
	"runtime/debug"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/server/internal/platform/event"
)

type Status struct {
	Ready         bool
	Version       string
	StartedAt     time.Time
	UptimeSeconds int64
}

type Service struct {
	mu      sync.RWMutex
	status  Status
	clock   func() time.Time
	journal *event.Journal
}

func New(journal *event.Journal, clock func() time.Time) *Service {
	version := "dev"
	if build, ok := debug.ReadBuildInfo(); ok && build.Main.Version != "" && build.Main.Version != "(devel)" {
		version = build.Main.Version
	}
	return &Service{status: Status{Version: version, StartedAt: clock()}, clock: clock, journal: journal}
}

func (s *Service) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Ready {
		return nil
	}
	if err := s.journal.PublishStarted(s.clock(), s.status.Version); err != nil {
		return err
	}
	s.status.Ready = true
	return nil
}

func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Ready = false
	s.journal.Close()
}

func (s *Service) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	status := s.status
	status.UptimeSeconds = max(0, int64(s.clock().Sub(status.StartedAt)/time.Second))
	status.StartedAt = status.StartedAt.UTC()
	return status
}

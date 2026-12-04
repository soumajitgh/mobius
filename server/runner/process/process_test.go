package process

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProcessSpecValidation(t *testing.T) {
	executable, err := os.Executable()
	require.NoError(t, err)
	root := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(root, "outside")
	require.NoError(t, os.Symlink(outside, link))
	require.NoError(t, os.WriteFile(filepath.Join(root, "plain"), []byte("file"), 0o600))

	valid := ProcessSpec{Executable: executable, WorkingDir: root, Args: []string{"two words", "$literal"}}
	cmd, err := valid.command([]string{root})
	require.NoError(t, err)
	require.Equal(t, append([]string{executable}, valid.Args...), cmd.Args)
	require.NotNil(t, cmd.Env)
	require.Empty(t, cmd.Env)
	for name, change := range map[string]func(*ProcessSpec){
		"relative executable":       func(s *ProcessSpec) { s.Executable = "test" },
		"directory executable":      func(s *ProcessSpec) { s.Executable = root },
		"non-executable":            func(s *ProcessSpec) { s.Executable = filepath.Join(root, "plain") },
		"relative directory":        func(s *ProcessSpec) { s.WorkingDir = "." },
		"missing directory":         func(s *ProcessSpec) { s.WorkingDir = filepath.Join(root, "absent") },
		"file directory":            func(s *ProcessSpec) { s.WorkingDir = filepath.Join(root, "plain") },
		"outside directory":         func(s *ProcessSpec) { s.WorkingDir = outside },
		"symlink outside directory": func(s *ProcessSpec) { s.WorkingDir = link },
		"NUL in arguments":          func(s *ProcessSpec) { s.Args = []string{"a\x00b"} },
		"malformed environment":     func(s *ProcessSpec) { s.Env = []string{"KEY"} },
		"invalid environment key":   func(s *ProcessSpec) { s.Env = []string{"A B=c"} },
		"duplicate environment key": func(s *ProcessSpec) { s.Env = []string{"KEY=a", "KEY=b"} },
		"reserved environment key":  func(s *ProcessSpec) { s.Env = []string{"MOBIUS_RUNNER_TOKEN=hidden"} },
		"NUL in environment":        func(s *ProcessSpec) { s.Env = []string{"KEY=a\x00b"} },
	} {
		t.Run(name, func(t *testing.T) {
			spec := valid
			change(&spec)
			_, err := spec.command([]string{root})
			require.ErrorIs(t, err, ErrInvalidSpec)
			require.NotContains(t, err.Error(), "hidden")
		})
	}
}

func TestIdleShutdown(t *testing.T) {
	s := NewSupervisor(Config{}, slog.New(slog.DiscardHandler))
	require.Equal(t, ProcessStatus{State: Idle}, s.Status())
	require.NoError(t, s.Stop(t.Context()))
	if !supportsProcesses {
		_, err := s.Start(ProcessSpec{})
		require.ErrorIs(t, err, ErrUnsupportedPlatform)
	}
	require.NoError(t, s.Shutdown(t.Context()))
	require.NoError(t, s.Shutdown(t.Context()))
	_, err := s.Start(ProcessSpec{})
	require.ErrorIs(t, err, ErrSupervisorClosed)
	require.True(t, s.Status().Closed)
}

package sandbox

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox/docker"
)

const taskRemoveTimeout = 20 * time.Second

// TaskFunc uses a throwaway container: exec runs a command in it, and target is
// where the task's directory is mounted.
type TaskFunc = func(exec func(ctx context.Context, argv []string, stdin io.Reader, stdout io.Writer) (int, error), target string) error

// task describes a throwaway container that belongs to no session.
type task struct {
	// kind is the container's resource label.
	kind string
	// label and prefix identify the container by its directory.
	label, prefix string
	// dir is the only directory the container can write to on the host.
	dir string
}

// runTask starts a container from the base image with the task's directory and
// the harness versions mounted, passes it to use and removes it afterwards. A
// later call for the same directory replaces the container of an earlier one.
func (m *Lifecycle) runTask(ctx context.Context, t task, use TaskFunc) (err error) {
	image, err := m.imageID(ctx, "")
	if err != nil {
		return err
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(t.dir)))[:24]
	labels := map[string]string{docker.ManagedLabel: "true", resourceLabel: t.kind, t.label: id}
	stale, err := m.find(ctx, labels)
	if err != nil {
		return err
	}
	if stale.ID != "" {
		if err := m.engine.Discard(ctx, stale.ID); err != nil {
			return fmt.Errorf("replace %s container: %w", t.kind, err)
		}
	}
	if err := m.engine.Create(ctx, docker.ContainerSpec{
		Name: t.prefix + id, ImageID: image, Workspace: t.dir, Harnesses: m.harnesses, Labels: labels,
		NanoCPUs: int64(math.Round(m.limits.CPUs * 1e9)), MemoryBytes: m.limits.MemoryBytes, PIDs: m.limits.PIDs,
	}); err != nil {
		return fmt.Errorf("create %s container: %w", t.kind, err)
	}
	c, err := m.find(ctx, labels)
	if err != nil {
		return err
	}
	if c.ID == "" {
		return fmt.Errorf("%s container disappeared", t.kind)
	}
	defer func() {
		// Removing the container also ends a command that outlived ctx.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), taskRemoveTimeout)
		defer cancel()
		if removeErr := m.engine.Discard(ctx, c.ID); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove %s container: %w", t.kind, removeErr))
		}
	}()
	if err := m.engine.Start(ctx, c.ID); err != nil {
		return fmt.Errorf("start %s container: %w", t.kind, err)
	}
	return use(func(ctx context.Context, argv []string, stdin io.Reader, stdout io.Writer) (int, error) {
		return m.engine.ExecInput(ctx, c.ID, argv, stdin, stdout, io.Discard)
	}, docker.WorkspaceTarget)
}

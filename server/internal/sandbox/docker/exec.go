package docker

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

// Exec runs an argv inside a managed container and streams its output.
func (b *Backend) Exec(ctx context.Context, id string, argv []string, stdout, stderr io.Writer) (int, error) {
	return b.ExecInput(ctx, id, argv, nil, stdout, stderr)
}

// ExecInput is Exec with stdin attached. The process sees EOF when stdin
// returns EOF or when the context ends and the connection closes.
func (b *Backend) ExecInput(ctx context.Context, id string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if _, err := b.inspect(ctx, id); err != nil {
		return 0, err
	}
	proc, err := b.client.ExecCreate(ctx, id, client.ExecCreateOptions{
		Cmd: argv, AttachStdin: stdin != nil, AttachStdout: true, AttachStderr: true,
	})
	if err != nil {
		return 0, err
	}
	attach, err := b.client.ExecAttach(ctx, proc.ID, client.ExecAttachOptions{})
	if err != nil {
		return 0, err
	}
	defer attach.Close()
	stop := context.AfterFunc(ctx, func() { _ = attach.Conn.SetReadDeadline(time.Now()) })
	defer stop()
	if stdin != nil {
		go func() {
			_, _ = io.Copy(attach.Conn, stdin)
			_ = attach.CloseWrite()
		}()
	}
	if _, err := stdcopy.StdCopy(stdout, stderr, attach.Reader); err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, err
	}
	result, err := b.client.ExecInspect(ctx, proc.ID, client.ExecInspectOptions{})
	if err != nil {
		return 0, err
	}
	if result.Running || result.ContainerID != id {
		return 0, fmt.Errorf("Docker exec %q did not report a completed process for container %q", proc.ID, id)
	}
	return result.ExitCode, nil
}

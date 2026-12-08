package docker

import (
	"context"
	"fmt"
	"io"
)

func (b *Backend) CheckRunner(ctx context.Context, id string) error {
	exit, err := b.Exec(ctx, id, []string{"/mobius-runner", "healthcheck"}, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	if exit != 0 {
		return fmt.Errorf("runner health probe exited with code %d", exit)
	}
	return nil
}

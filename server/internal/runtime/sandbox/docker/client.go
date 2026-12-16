// Package docker provides the Docker Engine backend for Mobius sandboxes.
package docker

import (
	"context"
	"fmt"

	"github.com/moby/moby/client"
)

type Backend struct {
	client *client.Client
}

// New connects to the local Docker Engine using the standard DOCKER_* settings.
func New(ctx context.Context) (*Backend, error) {
	engine, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("configure Docker client: %w", err)
	}
	if _, err := engine.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true}); err != nil {
		_ = engine.Close()
		return nil, fmt.Errorf("connect to Docker: %w", err)
	}
	return &Backend{client: engine}, nil
}

func (b *Backend) Close() error {
	return b.client.Close()
}

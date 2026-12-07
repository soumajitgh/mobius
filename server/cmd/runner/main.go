package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/soumajitgh/mobius/server/internal/runner"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == "environment" {
		return runner.ServeEnvironment(ctx)
	}
	if len(args) == 2 && args[0] == "operation" {
		return runner.EnvironmentOperation(ctx, args[1], os.Stdout)
	}
	if len(args) == 1 && args[0] == "healthcheck" {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return runner.CheckHealth(probe, runner.LocalURL)
	}
	if len(args) != 0 {
		return fmt.Errorf("usage: mobius-runner [environment|healthcheck|operation JSON]")
	}
	return runner.Run(ctx)
}

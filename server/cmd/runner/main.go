package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/soumajitgh/mobius/server/internal/runner"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == "healthcheck" {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return runner.CheckHealth(probe, runner.LocalURL)
	}
	if len(args) == 1 && strings.HasPrefix(args[0], "builder-") {
		return runner.Builder(ctx, args[0])
	}
	if len(args) == 1 && args[0] == protocol.StartCommand {
		return runner.SessionStart(ctx, os.Stdin, os.Stdout)
	}
	if len(args) == 2 && args[0] == protocol.DeleteCommand {
		return runner.SessionDelete(ctx, args[1])
	}
	if len(args) != 0 {
		return fmt.Errorf("usage: mobius-runner [healthcheck | %s | %s SESSION]", protocol.StartCommand, protocol.DeleteCommand)
	}
	return runner.Run(ctx)
}

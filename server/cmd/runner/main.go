package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/soumajitgh/mobius/server/runner"
)

func main() {
	os.Exit(run())
}

func run() int {
	host := flag.String("listen-host", "127.0.0.1", "IPv4 address to bind inside this process's network namespace")
	flag.Parse()
	cfg, err := runner.LoadConfig(os.LookupEnv)
	if err != nil {
		slog.Error("configure Runner", "error", err)
		return 1
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runner.Run(ctx, cfg, *host, log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("Runner stopped", "error", err)
		return 1
	}
	return 0
}

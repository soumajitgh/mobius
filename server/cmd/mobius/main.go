package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/soumajitgh/mobius/server/internal/app"
	"github.com/soumajitgh/mobius/server/internal/config"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func main() {
	os.Exit(run())
}

func run() int {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "rekey-agent-creds":
			return runRekey(os.Args[2:])
		case "connect-chatgpt", "signout-chatgpt":
			return runChatGPT(os.Args[1], os.Args[2:])
		}
	}
	development := os.Getenv("APP_ENV") == "development"
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		newLogger(zap.InfoLevel, development).Errorf("invalid server configuration error=%q", err)
		return 1
	}
	logger := newLogger(cfg.LogLevel, development)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, cfg, logger); err != nil {
		logger.Errorf("server stopped with an error error=%q", err)
		return 1
	}
	return 0
}

func newLogger(level zapcore.Level, development bool) *zap.SugaredLogger {
	encoder := zap.NewDevelopmentEncoderConfig()
	if development {
		encoder.EncodeLevel = zapcore.CapitalColorLevelEncoder
	}
	core := zapcore.NewCore(zapcore.NewConsoleEncoder(encoder), zapcore.Lock(os.Stderr), level)
	return zap.New(core).Sugar()
}

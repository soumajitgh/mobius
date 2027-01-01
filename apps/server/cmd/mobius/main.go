package main

import (
	"context"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/soumajitgh/mobius/apps/server/internal/app"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/config"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func main() {
	os.Exit(run())
}

func run() int {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "create-project":
			return runCreateProject(os.Args[2:])
		case "rekey-agent-creds":
			return runRekey(os.Args[2:])
		case "connect-chatgpt", "signout-chatgpt":
			return runChatGPT(os.Args[1], os.Args[2:])
		}
	}
	if err := config.LoadDotEnv(); err != nil {
		newLogger(zap.InfoLevel, os.Getenv("MOBIUS_SERVER_APP_ENV") == "development").Errorf("invalid .env configuration error=%q", err)
		return 1
	}
	development := os.Getenv("MOBIUS_SERVER_APP_ENV") == "development"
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
	return newLoggerWithSink(level, development, zapcore.Lock(os.Stderr))
}

func newLoggerWithSink(level zapcore.Level, development bool, sink zapcore.WriteSyncer) *zap.SugaredLogger {
	encoder := zap.NewDevelopmentEncoderConfig()
	if development {
		encoder.EncodeTime = zapcore.TimeEncoderOfLayout("15:04:05.000")
		encoder.EncodeLevel = paddedCapitalColorLevelEncoder
		encoder.ConsoleSeparator = " "
	}
	core := zapcore.NewCore(zapcore.NewConsoleEncoder(encoder), sink, level)
	return zap.New(core).Sugar()
}

func paddedCapitalColorLevelEncoder(level zapcore.Level, enc zapcore.PrimitiveArrayEncoder) {
	zapcore.CapitalColorLevelEncoder(level, &paddedLevelEncoder{
		PrimitiveArrayEncoder: enc,
		pad:                   max(0, 5-len(level.CapitalString())),
	})
}

type paddedLevelEncoder struct {
	zapcore.PrimitiveArrayEncoder
	pad int
}

func (p *paddedLevelEncoder) AppendString(value string) {
	if p.pad > 0 {
		value += strings.Repeat(" ", p.pad)
	}
	p.PrimitiveArrayEncoder.AppendString(value)
}

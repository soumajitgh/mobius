package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

func TestNewLoggerDevelopmentFormat(t *testing.T) {
	var buf bytes.Buffer
	log := newLoggerWithSink(zapcore.DebugLevel, true, zapcore.AddSync(&buf))

	log.Debug("debug message")
	log.Info("info message")
	log.Warn("warn message")
	log.Error("error message")
	_ = log.Sync()

	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 log lines, got %d: %q", len(lines), buf.String())
	}
	ansi := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	shortTime := regexp.MustCompile(`^\d{2}:\d{2}:\d{2}\.\d{3} `)
	wantPrefixes := []string{"DEBUG ", "INFO  ", "WARN  ", "ERROR "}

	for i, line := range lines {
		if strings.Contains(line, "\t") {
			t.Errorf("line %d should not contain tabs: %q", i, line)
		}
		if !ansi.MatchString(line) {
			t.Errorf("line %d expected ANSI level color: %q", i, line)
		}
		plain := ansi.ReplaceAllString(line, "")
		if !shortTime.MatchString(plain) {
			t.Errorf("line %d expected HH:MM:SS.mmm timestamp, got %q", i, plain)
		}
		rest := shortTime.ReplaceAllString(plain, "")
		if !strings.HasPrefix(rest, wantPrefixes[i]) {
			t.Errorf("line %d got %q, want prefix %q", i, rest, wantPrefixes[i])
		}
	}
}

func TestNewLoggerProductionFormat(t *testing.T) {
	var buf bytes.Buffer
	log := newLoggerWithSink(zapcore.InfoLevel, false, zapcore.AddSync(&buf))

	log.Info("started")
	_ = log.Sync()

	line := strings.TrimSpace(buf.String())
	if strings.Contains(line, "\x1b[") {
		t.Fatalf("production log should be uncolored: %q", line)
	}
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T`).MatchString(line) {
		t.Fatalf("production log expected ISO8601 timestamp: %q", line)
	}
	if !strings.Contains(line, "\tINFO\tstarted") {
		t.Fatalf("unexpected production line: %q", line)
	}
}

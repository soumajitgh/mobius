package httpserver

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/event"
	"github.com/soumajitgh/mobius/server/internal/system"
	"github.com/soumajitgh/mobius/server/internal/web"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestRouterLogsReadableDevRequests(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	logger := zap.New(core).Sugar()
	journal := event.New(16)
	svc := system.New(journal, time.Now)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	router := Router(t.Context(), svc, journal, NewStream(journal, api.WriteProblem), nil, nil, nil, web.Projects{}, nil, nil, config.Config{Production: false}, logger)

	for _, path := range []string{"/healthz", "/does-not-exist"} {
		req := httptest.NewRequest(http.MethodGet, "http://example.org"+path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
	}

	entries := logs.All()
	if len(entries) != 2 {
		t.Fatalf("expected 2 log entries, got %d", len(entries))
	}
	if entries[0].Level != zapcore.InfoLevel || !strings.Contains(entries[0].Message, "GET  /healthz") || !strings.Contains(entries[0].Message, " 200 ") {
		t.Fatalf("unexpected 200 entry: level=%v msg=%q", entries[0].Level, entries[0].Message)
	}
	if entries[1].Level != zapcore.WarnLevel || !strings.Contains(entries[1].Message, "GET  /does-not-exist") || !strings.Contains(entries[1].Message, " 404 ") {
		t.Fatalf("unexpected 404 entry: level=%v msg=%q", entries[1].Level, entries[1].Message)
	}
}

func TestRouterLogsProductionFormat(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	logger := zap.New(core).Sugar()
	journal := event.New(16)
	svc := system.New(journal, time.Now)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Production: true, Proxy: netip.MustParsePrefix("127.0.0.1/32")}
	router := Router(t.Context(), svc, journal, NewStream(journal, api.WriteProblem), nil, nil, nil, web.Projects{}, nil, nil, cfg, logger)

	req := httptest.NewRequest(http.MethodGet, "http://example.org/healthz", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("expected 1 log entry, got %d", len(entries))
	}
	msg := entries[0].Message
	if !strings.HasPrefix(msg, "HTTP request request_id=") || !strings.Contains(msg, `method="GET" route="/healthz" status=200`) {
		t.Fatalf("unexpected production HTTP log: %q", msg)
	}
}

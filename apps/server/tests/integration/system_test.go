package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	systemhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/system/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

func TestSystemHealthAndReadinessLifecycle(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithNotStarted())
	client := app.Client()

	// Before System.Start: /healthz is 200, /readyz is 503, /api/v1/system/status reports ready=false.
	var health systemhttp.Health
	client.Get(t, "/healthz").ExpectStatus(t, http.StatusOK).DecodeData(t, &health)
	if health.Status != systemhttp.HealthStatusOk {
		t.Fatalf("health.status = %q, want %q", health.Status, systemhttp.HealthStatusOk)
	}

	client.Get(t, "/readyz").ExpectProblem(t, http.StatusServiceUnavailable, "not_ready")

	var status httpkit.SystemStatus
	client.Get(t, "/api/v1/system/status").ExpectStatus(t, http.StatusOK).DecodeData(t, &status)
	if status.Ready || status.Status != httpkit.SystemStatusStatusUnavailable {
		t.Fatalf("pre-start status = %+v, want ready=false status=unavailable", status)
	}

	// After System.Start: /readyz and /api/v1/system/status report ready=true and track uptime.
	app.StartSystem(t)
	app.Clock.Advance(42 * time.Second)

	var readyStatus httpkit.SystemStatus
	client.Get(t, "/readyz").ExpectStatus(t, http.StatusOK).DecodeData(t, &readyStatus)
	if !readyStatus.Ready || readyStatus.Status != httpkit.SystemStatusStatusOk {
		t.Fatalf("readyz status = %+v, want ready=true status=ok", readyStatus)
	}
	if readyStatus.UptimeSeconds != 42 {
		t.Fatalf("uptime_seconds = %d, want 42", readyStatus.UptimeSeconds)
	}

	var sysStatus httpkit.SystemStatus
	client.Get(t, "/api/v1/system/status").ExpectStatus(t, http.StatusOK).DecodeData(t, &sysStatus)
	if !sysStatus.Ready || sysStatus.Version == "" || sysStatus.UptimeSeconds != 42 {
		t.Fatalf("system status = %+v, want ready=true non-empty version uptime=42", sysStatus)
	}

	// After System.Stop: /readyz returns 503 again while /healthz stays 200.
	app.StopSystem()
	client.Get(t, "/readyz").ExpectProblem(t, http.StatusServiceUnavailable, "not_ready")
	client.Get(t, "/healthz").ExpectStatus(t, http.StatusOK)
}

func TestSystemEventsReplayAndCursorValidation(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	client := app.Client()

	var firstPage systemhttp.EventPage
	client.Get(t, "/api/v1/system/events").ExpectStatus(t, http.StatusOK).DecodeData(t, &firstPage)
	if firstPage.StreamId == "" {
		t.Fatal("expected non-empty stream_id")
	}
	if len(firstPage.Events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(firstPage.Events))
	}
	ev := firstPage.Events[0]
	if ev.Sequence != 1 || ev.Type != "system.started" || ev.Version != 1 || ev.StreamId != firstPage.StreamId {
		t.Fatalf("unexpected initial event: %+v", ev)
	}
	if firstPage.HasMore || firstPage.OldestSequence != 1 || firstPage.LatestSequence != 1 {
		t.Fatalf("unexpected initial page metadata: %+v", firstPage)
	}

	// Replaying after the latest sequence returns an empty page.
	var caughtUp systemhttp.EventPage
	client.Get(t, fmt.Sprintf("/api/v1/system/events?stream_id=%s&after=1", firstPage.StreamId)).
		ExpectStatus(t, http.StatusOK).
		DecodeData(t, &caughtUp)
	if len(caughtUp.Events) != 0 || caughtUp.HasMore || caughtUp.LatestSequence != 1 {
		t.Fatalf("unexpected caught-up page: %+v", caughtUp)
	}

	// Publish two more events and paginate with limit=1.
	app.Clock.Advance(time.Second)
	if err := app.Journal.PublishStarted(app.Clock.Now(), "test-v2"); err != nil {
		t.Fatalf("publish event 2: %v", err)
	}
	app.Clock.Advance(time.Second)
	if err := app.Journal.PublishStarted(app.Clock.Now(), "test-v3"); err != nil {
		t.Fatalf("publish event 3: %v", err)
	}

	var page2 systemhttp.EventPage
	client.Get(t, fmt.Sprintf("/api/v1/system/events?stream_id=%s&after=1&limit=1", firstPage.StreamId)).
		ExpectStatus(t, http.StatusOK).
		DecodeData(t, &page2)
	if len(page2.Events) != 1 || page2.Events[0].Sequence != 2 || !page2.HasMore || page2.LatestSequence != 3 {
		t.Fatalf("unexpected page 2: %+v", page2)
	}

	var page3 systemhttp.EventPage
	client.Get(t, fmt.Sprintf("/api/v1/system/events?stream_id=%s&after=2&limit=1", firstPage.StreamId)).
		ExpectStatus(t, http.StatusOK).
		DecodeData(t, &page3)
	if len(page3.Events) != 1 || page3.Events[0].Sequence != 3 || page3.HasMore {
		t.Fatalf("unexpected page 3: %+v", page3)
	}

	// Mismatched stream_id returns 409 stream_reset.
	client.Get(t, fmt.Sprintf("/api/v1/system/events?stream_id=%s&after=1", uuid.NewString())).
		ExpectProblem(t, http.StatusConflict, "stream_reset")

	// Invalid cursors return 400 invalid_cursor.
	for _, query := range []string{
		"after=-1",
		"after=abc",
		"stream_id=not-a-uuid",
	} {
		client.Get(t, "/api/v1/system/events?"+query).
			ExpectProblem(t, http.StatusBadRequest, "invalid_cursor")
	}
}

func TestSystemWebSocketStream(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithCORSOrigins("https://dashboard.example.com"))

	// Initial connection replays system.started.
	ws := app.MustDialWS(t, "/api/v1/system/stream", http.Header{
		"Origin": {"http://localhost:5173"},
	})
	var first systemhttp.SystemEvent
	ws.ReadJSON(t, 3*time.Second, &first)
	if first.Sequence != 1 || first.Type != "system.started" || first.StreamId == "" {
		t.Fatalf("unexpected replayed WS event: %+v", first)
	}

	// Live event arrives over an already-connected WebSocket.
	app.Clock.Advance(time.Second)
	if err := app.Journal.PublishStarted(app.Clock.Now(), "live-v2"); err != nil {
		t.Fatalf("publish live event: %v", err)
	}
	var live systemhttp.SystemEvent
	ws.ReadJSON(t, 3*time.Second, &live)
	if live.Sequence != 2 || live.Payload["version"] != "live-v2" {
		t.Fatalf("unexpected live WS event: %+v", live)
	}

	// Unsolicited client messages are rejected with StatusPolicyViolation.
	ws.WriteText(t, 3*time.Second, `{"hello":"world"}`)
	if code := ws.ExpectClose(t, 3*time.Second); code != websocket.StatusPolicyViolation {
		t.Fatalf("WS close status after client message = %v, want %v", code, websocket.StatusPolicyViolation)
	}

	// Cursor resume skips already-seen events and receives subsequent ones.
	resumed := app.MustDialWS(t, fmt.Sprintf("/api/v1/system/stream?stream_id=%s&after=2", first.StreamId), http.Header{
		"Origin": {"https://dashboard.example.com"},
	})
	app.Clock.Advance(time.Second)
	if err := app.Journal.PublishStarted(app.Clock.Now(), "live-v3"); err != nil {
		t.Fatalf("publish event 3: %v", err)
	}
	var third systemhttp.SystemEvent
	resumed.ReadJSON(t, 3*time.Second, &third)
	if third.Sequence != 3 || third.Payload["version"] != "live-v3" {
		t.Fatalf("unexpected resumed WS event: %+v", third)
	}
	resumed.Close()

	// Rejected upgrades return structured Problem+JSON responses.
	_, resp, err := app.DialWS(t, "/api/v1/system/stream", http.Header{
		"Origin": {"https://evil.example.com"},
	})
	if err == nil || resp == nil {
		t.Fatalf("expected disallowed origin WS dial to fail with HTTP response, got err=%v resp=%v", err, resp)
	}
	resp.ExpectProblem(t, http.StatusForbidden, "origin_forbidden")

	_, resp, err = app.DialWS(t, "/api/v1/system/stream?after=1", nil)
	if err == nil || resp == nil {
		t.Fatalf("expected invalid cursor WS dial to fail, got err=%v resp=%v", err, resp)
	}
	resp.ExpectProblem(t, http.StatusBadRequest, "invalid_cursor")

	_, resp, err = app.DialWS(t, fmt.Sprintf("/api/v1/system/stream?stream_id=%s&after=1", uuid.NewString()), nil)
	if err == nil || resp == nil {
		t.Fatalf("expected mismatched stream_id WS dial to fail, got err=%v resp=%v", err, resp)
	}
	resp.ExpectProblem(t, http.StatusConflict, "stream_reset")
}

func TestSystemOpenAPIDocsInDevVsProduction(t *testing.T) {
	t.Parallel()

	devApp := harness.New(t)
	docResp := devApp.Client().Get(t, "/openapi.json").ExpectStatus(t, http.StatusOK)
	if !json.Valid(docResp.Body) {
		t.Fatalf("/openapi.json returned invalid JSON")
	}
	devApp.Client().Get(t, "/docs").ExpectStatus(t, http.StatusOK)

	prodApp := harness.New(t, harness.WithProduction(), harness.WithTrustedProxy("127.0.0.0/8"))
	proxied := prodApp.Client().WithHeader("X-Forwarded-Proto", "https")
	proxied.Get(t, "/openapi.json").ExpectProblem(t, http.StatusNotFound, "not_found")
	proxied.Get(t, "/docs").ExpectProblem(t, http.StatusNotFound, "not_found")
}

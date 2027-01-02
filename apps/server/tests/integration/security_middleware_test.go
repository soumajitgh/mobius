package integration_test

import (
	"net/http"
	"strings"
	"testing"

	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

func TestAuthHeadersAndRoutingErrors(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.BootstrapOwner(t, harness.DefaultOwner())
	client := app.Client()

	// Missing Bearer header produces 401 with realm-only WWW-Authenticate.
	resp := client.Get(t, "/api/v1/account")
	resp.ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	resp.ExpectHeader(t, "WWW-Authenticate", `Bearer realm="mobius"`)

	// Present but invalid Bearer token produces 401 with error="invalid_token".
	badAuth := client.WithBearer("not-a-valid-jwt").Get(t, "/api/v1/account")
	badAuth.ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	badAuth.ExpectHeader(t, "WWW-Authenticate", `Bearer realm="mobius", error="invalid_token"`)

	// Unknown path returns 404 Problem+JSON with baseline headers.
	notFound := client.Get(t, "/api/v1/does-not-exist")
	notFound.ExpectProblem(t, http.StatusNotFound, "not_found")
	notFound.ExpectHeaderPresent(t, "X-Request-ID")
	notFound.ExpectHeader(t, "X-Content-Type-Options", "nosniff")

	// Wrong HTTP method on a registered path returns 405 with Allow header.
	wrongMethod := client.Delete(t, "/api/v1/system/status")
	wrongMethod.ExpectProblem(t, http.StatusMethodNotAllowed, "method_not_allowed")
	if allow := wrongMethod.Header.Get("Allow"); !strings.Contains(allow, http.MethodGet) {
		t.Fatalf("Allow header = %q, want GET included", allow)
	}
}

func TestSecurityHeadersAndProductionTransport(t *testing.T) {
	t.Parallel()

	devApp := harness.New(t)
	resp := devApp.Client().Get(t, "/api/v1/system/status").ExpectStatus(t, http.StatusOK)
	resp.ExpectHeaderPresent(t, "X-Request-ID")
	resp.ExpectHeader(t, "X-Content-Type-Options", "nosniff")
	resp.ExpectHeader(t, "X-Frame-Options", "DENY")
	resp.ExpectHeader(t, "Referrer-Policy", "no-referrer")
	resp.ExpectHeader(t, "Cache-Control", "no-store")

	// Production mode rejects plain HTTP without a trusted TLS-terminating proxy.
	prodNoProxy := harness.New(t, harness.WithProduction())
	prodNoProxy.Client().Get(t, "/api/v1/system/status").
		ExpectProblem(t, http.StatusForbidden, "https_required")
	prodNoProxy.Client().WithHeader("X-Forwarded-Proto", "https").
		Get(t, "/api/v1/system/status").
		ExpectProblem(t, http.StatusForbidden, "https_required")

	// Production mode behind a trusted proxy accepts forwarded HTTPS and sets HSTS.
	prodProxy := harness.New(t, harness.WithProduction(), harness.WithTrustedProxy("127.0.0.0/8"))
	prodProxy.Client().Get(t, "/api/v1/system/status").
		ExpectProblem(t, http.StatusForbidden, "https_required")
	secureResp := prodProxy.Client().WithHeader("X-Forwarded-Proto", "https").
		Get(t, "/api/v1/system/status").
		ExpectStatus(t, http.StatusOK)
	secureResp.ExpectHeader(t, "Strict-Transport-Security", "max-age=31536000")
}

func TestCORSPolicy(t *testing.T) {
	t.Parallel()

	// Development mode automatically permits loopback origins and rejects foreign origins.
	devApp := harness.New(t)
	devOK := devApp.Client().WithHeaders(map[string]string{
		"Origin":                        "http://localhost:5173",
		"Access-Control-Request-Method": http.MethodPost,
	}).Options(t, "/api/v1/sessions")
	devOK.ExpectStatus(t, http.StatusNoContent)
	devOK.ExpectHeader(t, "Access-Control-Allow-Origin", "http://localhost:5173")

	devApp.Client().WithHeaders(map[string]string{
		"Origin":                        "https://evil.example.com",
		"Access-Control-Request-Method": http.MethodPost,
	}).Options(t, "/api/v1/sessions").ExpectProblem(t, http.StatusForbidden, "origin_forbidden")

	// Production mode only permits explicitly configured origins (not unconfigured localhost).
	prodApp := harness.New(t,
		harness.WithProduction(),
		harness.WithTrustedProxy("127.0.0.0/8"),
		harness.WithCORSOrigins("https://web.example.com"),
	)
	proxied := prodApp.Client().WithHeader("X-Forwarded-Proto", "https")

	prodOK := proxied.WithHeaders(map[string]string{
		"Origin":                        "https://web.example.com",
		"Access-Control-Request-Method": http.MethodGet,
	}).Options(t, "/api/v1/projects")
	prodOK.ExpectStatus(t, http.StatusNoContent)
	prodOK.ExpectHeader(t, "Access-Control-Allow-Origin", "https://web.example.com")

	proxied.WithHeaders(map[string]string{
		"Origin":                        "http://localhost:5173",
		"Access-Control-Request-Method": http.MethodGet,
	}).Options(t, "/api/v1/projects").ExpectProblem(t, http.StatusForbidden, "origin_forbidden")
}

func TestStrictRequestDecodingAndValidation(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)

	// Unknown JSON field fails with 400 invalid_input.
	prob := authed.Post(t, "/api/v1/projects", `{"name":"demo","unknown_field":123}`).
		ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	if prob.Fields["body"] != "invalid" {
		t.Fatalf("fields = %v, want body=invalid", prob.Fields)
	}

	// Trailing garbage after JSON fails with 400 invalid_input.
	authed.Post(t, "/api/v1/projects", `{"name":"demo"}{"extra":1}`).
		ExpectProblem(t, http.StatusBadRequest, "invalid_input")

	// Malformed JSON fails with 400 invalid_input.
	authed.Post(t, "/api/v1/projects", `{not json`).
		ExpectProblem(t, http.StatusBadRequest, "invalid_input")

	// Unknown query parameter fails with 400 invalid_input naming the parameter.
	qProb := authed.Get(t, "/api/v1/auth/sessions?unexpected=1").
		ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	if qProb.Fields["unexpected"] != "unknown" {
		t.Fatalf("fields = %v, want unexpected=unknown", qProb.Fields)
	}

	// Oversized request body fails with 413 body_too_large.
	huge := `{"name":"` + strings.Repeat("a", 70*1024) + `"}`
	authed.Post(t, "/api/v1/projects", huge).
		ExpectProblem(t, http.StatusRequestEntityTooLarge, "body_too_large")
}

func TestIdempotencyReplayAndConflict(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	profile := app.SeedLLMProfile(t, owner.Id)
	proj1 := app.CreateProject(t, authed, "alpha")
	proj2 := app.CreateProject(t, authed, "beta")

	// Too-short Idempotency-Key fails validation.
	shortKeyProb := authed.WithIdempotencyKey("short").
		Post(t, "/api/v1/sessions", map[string]any{
			"project_id": proj1.Id,
			"profile_id": profile.ID,
		}).ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	if shortKeyProb.Fields["Idempotency-Key"] != "invalid" {
		t.Fatalf("fields = %v, want Idempotency-Key=invalid", shortKeyProb.Fields)
	}

	// Failed requests are not cached: reusing the same key with a valid payload succeeds.
	failThenOKKey := "idem-fail-then-ok-1"
	authed.WithIdempotencyKey(failThenOKKey).
		Post(t, "/api/v1/sessions", map[string]any{
			"project_id": "invalid-id!",
			"profile_id": profile.ID,
		}).ExpectProblem(t, http.StatusBadRequest, "invalid_input")

	var first sessionhttp.Session
	authed.WithIdempotencyKey(failThenOKKey).
		Post(t, "/api/v1/sessions", map[string]any{
			"project_id": proj1.Id,
			"profile_id": profile.ID,
		}).ExpectStatus(t, http.StatusCreated).
		ExpectHeaderPresent(t, "Location").
		DecodeData(t, &first)
	if first.Id == "" || first.ProjectId != proj1.Id {
		t.Fatalf("unexpected created session: %+v", first)
	}

	// Replaying the same Idempotency-Key with the same body returns the original session
	// without creating a second record.
	var replayed sessionhttp.Session
	authed.WithIdempotencyKey(failThenOKKey).
		Post(t, "/api/v1/sessions", map[string]any{
			"project_id": proj1.Id,
			"profile_id": profile.ID,
		}).ExpectStatus(t, http.StatusCreated).
		DecodeData(t, &replayed)
	if replayed.Id != first.Id {
		t.Fatalf("replayed session id = %q, want %q", replayed.Id, first.Id)
	}

	sessions, err := app.Sessions.List(t.Context(), proj1.Id)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected exactly 1 session after idempotent replay, got %d", len(sessions))
	}

	// Reusing the same Idempotency-Key with a different payload returns 409 idempotency_conflict.
	authed.WithIdempotencyKey(failThenOKKey).
		Post(t, "/api/v1/sessions", map[string]any{
			"project_id": proj2.Id,
			"profile_id": profile.ID,
		}).ExpectProblem(t, http.StatusConflict, "idempotency_conflict")
}

func TestRateLimiting(t *testing.T) {
	t.Parallel()

	t.Run("AuthLimit", func(t *testing.T) {
		t.Parallel()
		app := harness.New(t)
		owner := harness.DefaultOwner()
		app.BootstrapOwner(t, owner)
		client := app.Client()

		// AuthLimit allows a burst of 10 POST requests shared across setup/login/pairing;
		// BootstrapOwner consumed 1 token, so rapid login attempts trip 429 within 12 calls.
		// Invalid input skips password hashing, which is slow enough under load for the
		// limiter to refill between calls.
		var throttled *harness.Response
		for range 12 {
			resp := client.Post(t, "/api/v1/auth/login", identityhttp.LoginInput{Email: owner.Email})
			if resp.StatusCode == http.StatusTooManyRequests {
				throttled = resp
				break
			}
			resp.ExpectStatus(t, http.StatusBadRequest)
		}
		if throttled == nil {
			t.Fatal("expected AuthLimit to return 429 rate_limited within 12 rapid POST requests")
		}
		throttled.ExpectProblem(t, http.StatusTooManyRequests, "rate_limited")
		throttled.ExpectHeader(t, "Retry-After", "5")
	})

	t.Run("WriteLimit", func(t *testing.T) {
		t.Parallel()
		app := harness.New(t)
		_, _, authed := app.BootstrapAndLogin(t)

		// WriteLimit allows a burst of 20 mutating requests per account; rapid calls trip 429.
		var throttled *harness.Response
		for range 25 {
			resp := authed.Patch(t, "/api/v1/auth/sessions/current", identityhttp.UpdateCurrentAuthSessionInput{
				Model: "Test Device",
			})
			if resp.StatusCode == http.StatusTooManyRequests {
				throttled = resp
				break
			}
			resp.ExpectStatus(t, http.StatusNoContent)
		}
		if throttled == nil {
			t.Fatal("expected WriteLimit to return 429 rate_limited within 25 rapid PATCH requests")
		}
		throttled.ExpectProblem(t, http.StatusTooManyRequests, "rate_limited")
		throttled.ExpectHeader(t, "Retry-After", "2")
	})

	t.Run("ReadLimit", func(t *testing.T) {
		t.Parallel()
		app := harness.New(t)
		_, _, authed := app.BootstrapAndLogin(t)

		// ReadLimit allows a burst of 30 authenticated GET requests per account; rapid calls trip 429.
		var throttled *harness.Response
		for range 35 {
			resp := authed.Get(t, "/api/v1/account")
			if resp.StatusCode == http.StatusTooManyRequests {
				throttled = resp
				break
			}
			resp.ExpectStatus(t, http.StatusOK)
		}
		if throttled == nil {
			t.Fatal("expected ReadLimit to return 429 rate_limited within 35 rapid GET requests")
		}
		throttled.ExpectProblem(t, http.StatusTooManyRequests, "rate_limited")
		throttled.ExpectHeader(t, "Retry-After", "2")
	})
}

package integration_test

import (
	"bytes"
	"errors"
	"net/http"
	"slices"
	"testing"

	systemhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/system/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const sandboxImagesPath = "/api/v1/sandboxes/images"

func expectSandboxImages(t *testing.T, client *harness.Client, want ...systemhttp.SandboxImage) {
	t.Helper()
	resp := client.Get(t, sandboxImagesPath)
	if got := harness.Decode[systemhttp.SandboxImageList](t, resp, http.StatusOK); !slices.Equal(got.Images, want) {
		t.Fatalf("sandbox images = %+v, want %+v", got.Images, want)
	}
}

func TestSandboxImagesEmptyCatalog(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)

	// Clients iterate over the list, so it must be [] and not null.
	resp := authed.Get(t, sandboxImagesPath).ExpectStatus(t, http.StatusOK)
	if got := string(bytes.TrimSpace(resp.Body)); got != `{"data":{"items":[]}}` {
		t.Fatalf("empty catalog = %s", got)
	}
}

func TestSandboxImagesReportCurrentAvailability(t *testing.T) {
	t.Parallel()

	python := sandbox.ImageStatus{Name: "python", Reference: "registry.example.com/mobius-python:3.14", Available: true}
	golang := sandbox.ImageStatus{Name: "golang", Reference: "mobius-golang:latest", Available: false}
	app := harness.New(t, harness.WithSandboxImages(python, golang))
	_, _, authed := app.BootstrapAndLogin(t)

	// An image that cannot run stays in the list, marked unavailable.
	expectSandboxImages(t, authed,
		systemhttp.SandboxImage{Name: "golang", Reference: "mobius-golang:latest"},
		systemhttp.SandboxImage{Name: "python", Reference: "registry.example.com/mobius-python:3.14", Available: true},
	)

	// The administrator builds one image and removes the other while the server runs.
	golang.Available, python.Available = true, false
	app.SandboxImages.SetImages(python, golang)
	expectSandboxImages(t, authed,
		systemhttp.SandboxImage{Name: "golang", Reference: "mobius-golang:latest", Available: true},
		systemhttp.SandboxImage{Name: "python", Reference: "registry.example.com/mobius-python:3.14"},
	)
}

func TestSandboxImagesCatalogFailure(t *testing.T) {
	t.Parallel()

	core, logs := observer.New(zapcore.ErrorLevel)
	app := harness.New(t,
		harness.WithLogger(zap.New(core).Sugar()),
		harness.WithSandboxImages(sandbox.ImageStatus{Name: "python", Reference: "mobius-python:3.14", Available: true}))
	_, _, authed := app.BootstrapAndLogin(t)

	// The cause is for the server log only: it can name hosts and paths.
	cause := errors.New("dial unix /var/run/docker.sock: connection refused")
	app.SandboxImages.SetError(cause)
	resp := authed.Get(t, sandboxImagesPath)
	resp.ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	if bytes.Contains(resp.Body, []byte("docker.sock")) {
		t.Fatalf("response leaks the cause: %s", resp.Body)
	}
	logged := slices.ContainsFunc(logs.All(), func(e observer.LoggedEntry) bool {
		return e.Message == "list sandbox images" && e.ContextMap()["error"] == cause.Error()
	})
	if !logged {
		t.Fatalf("the cause was not logged: %+v", logs.All())
	}

	// The list works again as soon as Docker does.
	app.SandboxImages.SetError(nil)
	expectSandboxImages(t, authed,
		systemhttp.SandboxImage{Name: "python", Reference: "mobius-python:3.14", Available: true})
}

func TestSandboxImagesRequireAuth(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithSandboxImages(sandbox.ImageStatus{Name: "python", Reference: "mobius-python:3.14"}))
	app.Client().Get(t, sandboxImagesPath).ExpectProblem(t, http.StatusConflict, "onboarding_required")
	app.BootstrapOwner(t, harness.DefaultOwner())

	app.Client().Get(t, sandboxImagesPath).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	app.Client().WithBearer("not-a-token").Get(t, sandboxImagesPath).
		ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
}

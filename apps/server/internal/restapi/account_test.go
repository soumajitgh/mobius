package restapi_test

import (
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	"net/http"
	"testing"
)

func TestOnboardingStateAndCompletion(t *testing.T) {
	f := newProjectFixture(t)

	rec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/account/onboarding", f.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/account/onboarding got %d: %s", rec.Code, rec.Body.String())
	}
	var state identityhttp.OnboardingState
	if err := decodeData(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !state.Initialized {
		t.Fatalf("expected initialized=true, got %+v", state)
	}
	if state.Steps.Git.ConnectedCount == nil || state.Steps.Llm.ConnectedCount == nil {
		t.Fatal("missing connection counts")
	}

	completeRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/account/onboarding/complete", f.token, nil)
	if completeRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/account/onboarding/complete got %d: %s", completeRec.Code, completeRec.Body.String())
	}
	var after identityhttp.OnboardingState
	if err := decodeData(completeRec.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if !after.Completed || after.CurrentStep != identityhttp.OnboardingStateCurrentStepDone {
		t.Fatalf("expected completed=true step=done, got %+v", after)
	}
}

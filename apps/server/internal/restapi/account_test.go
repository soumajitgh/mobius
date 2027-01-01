package restapi_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
)

func TestOnboardingStateAndCompletion(t *testing.T) {
	f := newProjectFixture(t)

	rec := doAuthedJSON(t, f.router, http.MethodGet, "/api/v1/account/onboarding", f.token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/account/onboarding got %d: %s", rec.Code, rec.Body.String())
	}
	var state restapi.OnboardingState
	if err := json.NewDecoder(rec.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	if !state.Initialized {
		t.Fatalf("expected initialized=true, got %+v", state)
	}
	if len(state.GitProviders) == 0 || len(state.LlmProviders) == 0 {
		t.Fatalf("expected provider catalogs, got git=%d llm=%d", len(state.GitProviders), len(state.LlmProviders))
	}

	completeRec := doAuthedJSON(t, f.router, http.MethodPost, "/api/v1/account/onboarding/complete", f.token, nil)
	if completeRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/account/onboarding/complete got %d: %s", completeRec.Code, completeRec.Body.String())
	}
	var after restapi.OnboardingState
	if err := json.NewDecoder(completeRec.Body).Decode(&after); err != nil {
		t.Fatal(err)
	}
	if !after.Completed || after.CurrentStep != restapi.OnboardingStateCurrentStepDone {
		t.Fatalf("expected completed=true step=done, got %+v", after)
	}
}

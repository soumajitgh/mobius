package api

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"go.uber.org/zap"
)

// OnboardingDependencies bundles the services used by /api/v1/onboarding/state
// and /api/v1/onboarding/complete.
type OnboardingDependencies struct {
	Identity *identity.Service
	Git      GitConnectionManager
	LLM      *llm.Service
	Logger   *zap.SugaredLogger
}

// OnboardingStateRoutes mounts authenticated onboarding state and completion
// endpoints.
func OnboardingStateRoutes(reads, writes chi.Router, deps OnboardingDependencies) {
	if deps.Identity == nil {
		return
	}
	h := onboardingStateHandlers{OnboardingDependencies: deps}
	reads.Get("/api/v1/onboarding/state", h.state)
	writes.Post("/api/v1/onboarding/complete", h.complete)
}

type onboardingStateHandlers struct {
	OnboardingDependencies
}

func (h onboardingStateHandlers) state(w http.ResponseWriter, r *http.Request) {
	out, ok := h.buildState(w, r)
	if !ok {
		return
	}
	writeJSON(w, out)
}

func (h onboardingStateHandlers) complete(w http.ResponseWriter, r *http.Request) {
	if err := h.Identity.CompleteOnboarding(r.Context()); err != nil {
		if h.Logger != nil {
			h.Logger.Errorw("complete onboarding via API", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}
	out, ok := h.buildState(w, r)
	if !ok {
		return
	}
	writeJSON(w, out)
}

func (h onboardingStateHandlers) buildState(w http.ResponseWriter, r *http.Request) (OnboardingState, bool) {
	ctx := r.Context()
	owner := middleware.Principal(r).User.ID

	initialized, err := h.Identity.Initialized(ctx)
	if err != nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return OnboardingState{}, false
	}
	completed, err := h.Identity.OnboardingCompleted(ctx)
	if err != nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return OnboardingState{}, false
	}

	var gitConns []gitprovider.Connection
	if h.Git != nil {
		gitConns, err = h.Git.Connections(ctx, owner)
		if err != nil {
			if h.Logger != nil {
				h.Logger.Errorw("load onboarding Git connections", "error", err)
			}
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return OnboardingState{}, false
		}
	}
	gitList := buildGitConnectionList(h.Git, gitConns, time.Now().UTC())

	var llmConns []llm.ConnectionMetadata
	if h.LLM != nil {
		llmConns, err = h.LLM.ListConnections(ctx, owner)
		if err != nil {
			if h.Logger != nil {
				h.Logger.Errorw("load onboarding LLM connections", "error", err)
			}
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return OnboardingState{}, false
		}
	}
	llmList := buildLLMConnectionList(llmConns, isDirectLoopback(r))

	gitCount := len(gitList.Connections)
	llmCount := len(llmList.Connections)
	currentStep := OnboardingStateCurrentStepDone
	switch {
	case !initialized:
		currentStep = OnboardingStateCurrentStepAccount
	case !completed && gitCount == 0:
		currentStep = OnboardingStateCurrentStepGit
	case !completed:
		currentStep = OnboardingStateCurrentStepLlm
	}

	return OnboardingState{
		Initialized: initialized,
		Completed:   completed,
		CurrentStep: currentStep,
		Steps: OnboardingStepsSummary{
			Account: OnboardingStepStatus{
				Completed: initialized,
			},
			Git: OnboardingStepStatus{
				Completed:      completed || gitCount > 0,
				ConnectedCount: &gitCount,
			},
			Llm: OnboardingStepStatus{
				Completed:      completed || llmCount > 0,
				ConnectedCount: &llmCount,
			},
		},
		GitProviders: gitList.Providers,
		LlmProviders: llmList.Providers,
	}, true
}

package httpapi

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"go.uber.org/zap"
)

// GitConnectionLister lists Git connections for onboarding progress.
type GitConnectionLister interface {
	Connections(ctx context.Context, owner uuid.UUID) ([]gitprovider.Connection, error)
}

// OnboardingDependencies bundles the services used by /api/v1/account/onboarding
// and /api/v1/account/onboarding/complete.
type OnboardingDependencies struct {
	Identity *identity.Service
	Git      GitConnectionLister
	LLM      *llm.Service
	Logger   *zap.SugaredLogger
}

// OnboardingStateRoutes mounts authenticated onboarding state and completion
// endpoints.
func OnboardingStateRoutes(reads, writes httpkit.Group, deps OnboardingDependencies) {
	if deps.Identity == nil {
		return
	}
	h := onboardingStateHandlers{OnboardingDependencies: deps}
	httpkit.Register(reads, httpkit.Operation{
		ID: "getAccountOnboarding", Method: http.MethodGet, Path: "/api/v1/account/onboarding", Tag: "Account",
		Summary:     "Get full onboarding state",
		Description: "Returns onboarding progress and connection counts. Discover providers with GET /api/v1/providers.",
		Returns:     "Onboarding progress.",
	}, h.state)
	httpkit.Register(writes, httpkit.Operation{
		ID: "completeAccountOnboarding", Method: http.MethodPost, Path: "/api/v1/account/onboarding/complete", Tag: "Account",
		Summary: "Finish onboarding",
		Description: "Marks onboarding completed and returns the updated onboarding state. Repeating this call is " +
			"idempotent.",
		Returns: "Updated onboarding state.",
	}, h.complete)
}

type onboardingStateHandlers struct {
	OnboardingDependencies
}

func (h onboardingStateHandlers) state(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[OnboardingState], error) {
	out, err := h.buildState(ctx)
	if err != nil {
		return nil, err
	}
	return httpkit.Respond(out), nil
}

func (h onboardingStateHandlers) complete(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[OnboardingState], error) {
	if err := h.Identity.CompleteOnboarding(ctx); err != nil {
		if h.Logger != nil {
			h.Logger.Errorw("complete onboarding via API", "error", err)
		}
		return nil, httpkit.FailureInternalError.Problem()
	}
	out, err := h.buildState(ctx)
	if err != nil {
		return nil, err
	}
	return httpkit.Respond(out), nil
}

func (h onboardingStateHandlers) buildState(ctx context.Context) (OnboardingState, error) {
	owner := middleware.PrincipalFrom(ctx).User.ID

	initialized, err := h.Identity.Initialized(ctx)
	if err != nil {
		return OnboardingState{}, httpkit.FailureUnavailable.Problem()
	}
	completed, err := h.Identity.OnboardingCompleted(ctx)
	if err != nil {
		return OnboardingState{}, httpkit.FailureUnavailable.Problem()
	}

	var gitConns []gitprovider.Connection
	if h.Git != nil {
		gitConns, err = h.Git.Connections(ctx, owner)
		if err != nil {
			if h.Logger != nil {
				h.Logger.Errorw("load onboarding Git connections", "error", err)
			}
			return OnboardingState{}, httpkit.FailureUnavailable.Problem()
		}
	}

	var llmConns []llm.ConnectionMetadata
	if h.LLM != nil {
		llmConns, err = h.LLM.ListConnections(ctx, owner)
		if err != nil {
			if h.Logger != nil {
				h.Logger.Errorw("load onboarding LLM connections", "error", err)
			}
			return OnboardingState{}, httpkit.FailureUnavailable.Problem()
		}
	}

	gitCount := len(gitConns)
	llmCount := len(llmConns)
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
	}, nil
}

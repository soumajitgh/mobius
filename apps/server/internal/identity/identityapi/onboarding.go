package identityapi

import (
	"context"
	"net/http"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider/gitapi"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/llm/llmapi"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

// OnboardingDependencies bundles the services used by /api/v1/onboarding/state
// and /api/v1/onboarding/complete.
type OnboardingDependencies struct {
	Identity *identity.Service
	Git      gitapi.GitConnectionManager
	LLM      *llm.Service
	Logger   *zap.SugaredLogger
}

// OnboardingStateRoutes mounts authenticated onboarding state and completion
// endpoints.
func OnboardingStateRoutes(reads, writes rest.Group, deps OnboardingDependencies) {
	if deps.Identity == nil {
		return
	}
	h := onboardingStateHandlers{OnboardingDependencies: deps}
	rest.Register(reads, rest.Operation{
		ID: "getOnboardingState", Method: http.MethodGet, Path: "/api/v1/onboarding/state", Tag: "Identity",
		Summary: "Get full onboarding state",
		Description: "Returns the full onboarding progress, step states, and available Git and LLM provider catalogs " +
			"for completing initial setup.",
		Returns: "Full onboarding state and provider catalogs.",
	}, h.state)
	rest.Register(writes, rest.Operation{
		ID: "finishOnboarding", Method: http.MethodPost, Path: "/api/v1/onboarding/complete", Tag: "Identity",
		Summary: "Finish onboarding",
		Description: "Marks onboarding completed and returns the updated onboarding state. Repeating this call is " +
			"idempotent.",
		Returns: "Updated onboarding state.",
	}, h.complete)
}

type onboardingStateHandlers struct {
	OnboardingDependencies
}

func (h onboardingStateHandlers) state(ctx context.Context, _ *rest.NoInput) (*rest.Response[OnboardingState], error) {
	out, err := h.buildState(ctx)
	if err != nil {
		return nil, err
	}
	return rest.Respond(out), nil
}

func (h onboardingStateHandlers) complete(ctx context.Context, _ *rest.NoInput) (*rest.Response[OnboardingState], error) {
	if err := h.Identity.CompleteOnboarding(ctx); err != nil {
		if h.Logger != nil {
			h.Logger.Errorw("complete onboarding via API", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	out, err := h.buildState(ctx)
	if err != nil {
		return nil, err
	}
	return rest.Respond(out), nil
}

func (h onboardingStateHandlers) buildState(ctx context.Context) (OnboardingState, error) {
	owner := middleware.PrincipalFrom(ctx).User.ID

	initialized, err := h.Identity.Initialized(ctx)
	if err != nil {
		return OnboardingState{}, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	completed, err := h.Identity.OnboardingCompleted(ctx)
	if err != nil {
		return OnboardingState{}, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}

	var gitConns []gitprovider.Connection
	if h.Git != nil {
		gitConns, err = h.Git.Connections(ctx, owner)
		if err != nil {
			if h.Logger != nil {
				h.Logger.Errorw("load onboarding Git connections", "error", err)
			}
			return OnboardingState{}, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
		}
	}
	gitList := gitapi.BuildConnectionList(h.Git, gitConns, time.Now().UTC())

	var llmConns []llm.ConnectionMetadata
	if h.LLM != nil {
		llmConns, err = h.LLM.ListConnections(ctx, owner)
		if err != nil {
			if h.Logger != nil {
				h.Logger.Errorw("load onboarding LLM connections", "error", err)
			}
			return OnboardingState{}, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
		}
	}
	llmList := llmapi.BuildConnectionList(llmConns, llmapi.IsDirectLoopback(rest.HTTPRequest(ctx)))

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
	}, nil
}

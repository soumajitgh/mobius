package restapi

import (
	"context"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/identity"
)

func SetupRoutes(public, setupLimited Group, s *identity.Service) {
	h := authHandlers{service: s}
	register(public, operation{
		ID: "getSetupStatus", Method: http.MethodGet, Path: "/api/v1/auth/setup", Tag: "Auth",
		Summary: "Get setup status",
		Description: "Reports whether the installation already has its account. Clients send the user to setup " +
			"while initialized is false.",
		Returns: "Initialization state of the installation.",
	}, h.getSetupStatus)
	register(setupLimited, operation{
		ID: "setupAccount", Method: http.MethodPost, Path: "/api/v1/auth/setup", Tag: "Auth",
		Summary: "Create the installation account",
		Description: "Creates the single account of the installation during initial setup. Fails with 409 " +
			"already_initialized once the installation is initialized. Restrict network access to the server " +
			"until setup completes.",
		Status:  http.StatusCreated,
		Returns: "Account created.",
		Errors:  []int{http.StatusBadRequest, http.StatusConflict},
	}, h.setupAccount)
}

func (h authHandlers) getSetupStatus(ctx context.Context, _ *noInput) (*response[InstanceStatus], error) {
	ok, err := h.service.Initialized(ctx)
	if err != nil {
		return nil, problem(http.StatusServiceUnavailable, "unavailable")
	}
	return respond(InstanceStatus{Initialized: ok}), nil
}

func (h authHandlers) setupAccount(ctx context.Context, in *bodyInput[SetupInput]) (*created[Account], error) {
	input := in.Body
	account, err := h.service.Bootstrap(ctx, identity.BootstrapInput{
		Name:         input.Name,
		Email:        input.Email,
		Password:     input.Password,
		Confirmation: input.PasswordConfirmation,
	})
	if err != nil {
		return nil, identityError(err, "already_initialized")
	}
	return newResource("/api/v1/account", accountView(account)), nil
}

package httpapi

import (
	"context"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
)

func SetupRoutes(public, setupLimited httpkit.Group, s *identity.Service) {
	h := authHandlers{service: s}
	httpkit.Register(public, httpkit.Operation{
		ID: "getSetupStatus", Method: http.MethodGet, Path: "/api/v1/auth/setup", Tag: "Auth",
		Summary: "Get setup status",
		Description: "Reports whether the installation already has its account. Clients send the user to setup " +
			"while initialized is false.",
		Returns: "Initialization state of the installation.",
	}, h.getSetupStatus)
	httpkit.Register(setupLimited, httpkit.Operation{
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

func (h authHandlers) getSetupStatus(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[InstanceStatus], error) {
	ok, err := h.service.Initialized(ctx)
	if err != nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	return httpkit.Respond(InstanceStatus{Initialized: ok}), nil
}

func (h authHandlers) setupAccount(ctx context.Context, in *httpkit.BodyInput[SetupInput]) (*httpkit.Created[Account], error) {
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
	return httpkit.NewResource("/api/v1/account", accountView(account)), nil
}

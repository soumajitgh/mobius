package restapi

import (
	"context"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
)

func AccountRoutes(reads, writes Group, s *identity.Service, prefs PreferencesDependencies) {
	if s == nil {
		return
	}
	h := accountHandlers{service: s, prefs: prefs}
	register(reads, operation{
		ID: "getAccount", Method: http.MethodGet, Path: "/api/v1/account", Tag: "Account",
		Summary: "Get account",
		Description: "Returns the account of the access token. Clients call it after sign-in or pairing to verify the " +
			"tokens.",
		Returns: "The signed-in account.",
	}, h.getAccount)
	register(writes, operation{
		ID: "updateAccount", Method: http.MethodPatch, Path: "/api/v1/account", Tag: "Account",
		Summary:     "Update account",
		Description: "Changes the account's name, email or Git commit author overrides.",
		Returns:     "Updated account.",
		Errors:      []int{http.StatusBadRequest},
	}, h.updateAccount)
	h.registerPreferences(reads, writes)
}

type accountHandlers struct {
	service *identity.Service
	prefs   PreferencesDependencies
}

func accountView(u identity.Account) Account {
	out := Account{
		Id:       u.ID,
		Name:     u.Name,
		Email:    u.Email,
		Role:     AccountRole(u.Role),
		IsActive: u.IsActive,
	}
	if u.GitAuthorName != "" {
		v := u.GitAuthorName
		out.GitAuthorName = &v
	}
	if u.GitAuthorEmail != "" {
		v := u.GitAuthorEmail
		out.GitAuthorEmail = &v
	}
	return out
}

func (h accountHandlers) getAccount(ctx context.Context, _ *noInput) (*response[Account], error) {
	return respond(accountView(middleware.PrincipalFrom(ctx).User)), nil
}

func (h accountHandlers) updateAccount(ctx context.Context, in *bodyInput[UpdateAccountInput]) (*response[Account], error) {
	input := in.Body
	ownerID := middleware.PrincipalFrom(ctx).User.ID
	if err := h.service.Update(ctx, ownerID, identity.UpdateAccountInput{
		Name:           input.Name,
		Email:          input.Email,
		GitAuthorName:  input.GitAuthorName,
		GitAuthorEmail: input.GitAuthorEmail,
	}); err != nil {
		return nil, identityError(err, "conflict")
	}
	updated, err := h.service.Owner(ctx)
	if err != nil {
		return nil, identityError(err, "")
	}
	return respond(accountView(updated)), nil
}

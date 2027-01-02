package restapi

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
)

func PairingRoutes(authLimited, writes Group, s *identity.Service) {
	h := authHandlers{service: s}
	register(authLimited, operation{
		ID: "exchangePairingCode", Method: http.MethodPost, Path: "/api/v1/auth/pairing/exchange", Tag: "Auth",
		Summary: "Pair device",
		Description: "Exchanges a short-lived pairing code shown in the web dashboard for an access token and a " +
			"refresh token. The mobile app reads the code from a QR code of the form " +
			"mobius://pair?url=...&code=.... Codes expire after five minutes.",
		Returns: "Token pair for the paired device session.",
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusConflict},
	}, h.pair)
	register(writes, operation{
		ID: "issuePairingCode", Method: http.MethodPost, Path: "/api/v1/auth/pairing/code", Tag: "Auth",
		Summary: "Issue or rotate mobile pairing code",
		Description: "Returns the active short-lived pairing code for the signed-in session or rotates it when rotate " +
			"is true. Clients render pair_uri as a QR code.",
		Returns: "Active pairing code and deep-link URI.",
	}, h.issuePairingCode)
}

func (h authHandlers) pair(ctx context.Context, in *bodyInput[PairInput]) (*response[TokenPair], error) {
	r := httpRequest(ctx)
	pair, err := h.service.RedeemPairingCode(ctx, in.Body.Code, r.UserAgent(), middleware.IP(r))
	if err != nil {
		return nil, identityError(err, "")
	}
	return respond(tokenView(pair)), nil
}

func (h authHandlers) issuePairingCode(ctx context.Context, in *bodyInput[*PairingCodeInput]) (*response[PairingCodeResponse], error) {
	rotate := in.Body != nil && in.Body.Rotate != nil && *in.Body.Rotate
	principal := middleware.PrincipalFrom(ctx)
	issued, err := h.service.IssuePairingCode(principal, rotate)
	if err != nil {
		return nil, identityError(err, "")
	}
	serverURL := requestOriginURL(httpRequest(ctx))
	pairURI := fmt.Sprintf("mobius://pair?url=%s&code=%s", url.QueryEscape(serverURL), url.QueryEscape(issued.Code))
	return respond(PairingCodeResponse{
		Code:      issued.Code,
		ExpiresAt: issued.ExpiresAt.UTC(),
		ServerUrl: serverURL,
		PairUri:   pairURI,
	}), nil
}

func requestOriginURL(r *http.Request) string {
	scheme := "http"
	if middleware.Secure(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

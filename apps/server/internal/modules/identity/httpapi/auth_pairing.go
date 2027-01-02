package httpapi

import (
	"context"
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"
	"net/url"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
)

func PairingRoutes(authLimited, writes httpkit.Group, s *identity.Service) {
	h := authHandlers{service: s}
	httpkit.Register(authLimited, httpkit.Operation{
		ID: "exchangePairingCode", Method: http.MethodPost, Path: "/api/v1/auth/pairing/exchange", Tag: "Auth",
		Summary: "Pair device",
		Description: "Exchanges a short-lived pairing code shown in the web dashboard for an access token and a " +
			"refresh token. The mobile app reads the code from a QR code of the form " +
			"mobius://pair?url=...&code=.... Codes expire after five minutes.",
		Returns: "Token pair for the paired device session.",
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusConflict},
	}, h.pair)
	httpkit.Register(writes, httpkit.Operation{
		ID: "issuePairingCode", Method: http.MethodPost, Path: "/api/v1/auth/pairing/code", Tag: "Auth",
		Summary: "Issue or rotate mobile pairing code",
		Description: "Returns the active short-lived pairing code for the signed-in session or rotates it when rotate " +
			"is true. Clients render pair_uri as a QR code.",
		Returns: "Active pairing code and deep-link URI.",
	}, h.issuePairingCode)
}

func (h authHandlers) pair(ctx context.Context, in *httpkit.BodyInput[PairInput]) (*httpkit.Response[TokenPair], error) {
	r := httpkit.HTTPRequest(ctx)
	pair, err := h.service.RedeemPairingCode(ctx, in.Body.Code, r.UserAgent(), middleware.IP(r))
	if err != nil {
		return nil, identityError(err, "")
	}
	return httpkit.Respond(tokenView(pair)), nil
}

func (h authHandlers) issuePairingCode(ctx context.Context, in *httpkit.BodyInput[*PairingCodeInput]) (*httpkit.Response[PairingCodeResponse], error) {
	rotate := in.Body != nil && in.Body.Rotate != nil && *in.Body.Rotate
	principal := middleware.PrincipalFrom(ctx)
	issued, err := h.service.IssuePairingCode(principal, rotate)
	if err != nil {
		return nil, identityError(err, "")
	}
	serverURL := requestOriginURL(httpkit.HTTPRequest(ctx))
	pairURI := fmt.Sprintf("mobius://pair?url=%s&code=%s", url.QueryEscape(serverURL), url.QueryEscape(issued.Code))
	return httpkit.Respond(PairingCodeResponse{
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

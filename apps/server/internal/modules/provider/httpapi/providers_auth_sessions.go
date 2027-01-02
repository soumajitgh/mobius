package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/authsessions"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/provider"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
)

// signInReturnPath is the dashboard page that closes a finished sign-in tab.
const signInReturnPath = "/web/signin/return"

func authSessionView(s authsessions.AuthSession) LLMAuthSession {
	out := LLMAuthSession{
		Id:            s.ID,
		Provider:      s.Provider,
		ConnectionId:  s.ConnectionID,
		Status:        LLMAuthSessionStatus(s.Status),
		WantsCode:     s.WantsCode,
		CodeSubmitted: s.CodeSubmitted,
		Revision:      s.Revision,
		ExpiresAt:     s.ExpiresAt,
	}
	if s.AuthorizeURL != "" {
		u := s.AuthorizeURL
		out.AuthorizeUrl = &u
	}
	if s.ErrorCode != "" {
		c := s.ErrorCode
		out.ErrorCode = &c
	}
	if s.ErrorMessage != "" {
		m := s.ErrorMessage
		out.ErrorMessage = &m
	}
	return out
}

func (h *providerHandlers) registerAuth(reads, writes, slowWrites httpkit.Group) {
	httpkit.Register(slowWrites, httpkit.Operation{
		ID: "signOutProviderConnection", Method: http.MethodPost, Path: providerConnectionPath + "/signout", Tag: "Providers",
		Summary: "Sign out of an LLM subscription connection",
		Description: "Revokes credentials for a subscription-backed LLM connection while keeping its registration for " +
			"later reconnection.",
		Status:  http.StatusNoContent,
		Returns: "Signed out of subscription connection.",
		Errors:  []int{http.StatusNotFound, http.StatusBadGateway},
	}, h.signOut)
	if h.AuthSessions != nil {
		httpkit.Register(writes, httpkit.Operation{
			ID: "startProviderAuthSession", Method: http.MethodPost, Path: providerPath + "/auth-sessions", Tag: "Providers",
			Summary: "Start an LLM subscription sign-in session",
			Description: "Starts an asynchronous OAuth or CLI-backed subscription sign-in flow for the provider (or " +
				"reconnects an existing connection when connection_id is supplied). Poll the returned auth " +
				"session until authorize_url is ready or status reaches a terminal state.",
			Status:  http.StatusCreated,
			Returns: "Subscription auth session started.",
			Errors:  []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
		}, h.startAuthSession)
		httpkit.Register(reads, httpkit.Operation{
			ID: "getProviderAuthSession", Method: http.MethodGet, Path: providerPath + "/auth-sessions/{sessionId}", Tag: "Providers",
			Summary:     "Poll an LLM subscription sign-in session",
			Description: "Returns the current state of an in-flight or recently completed subscription auth session.",
			Returns:     "Current auth session state.",
			Errors:      []int{http.StatusNotFound},
		}, h.getAuthSession)
		httpkit.Register(writes, httpkit.Operation{
			ID: "submitProviderAuthCode", Method: http.MethodPost, Path: providerPath + "/auth-sessions/{sessionId}/code", Tag: "Providers",
			Summary:     "Submit a one-time authorization code",
			Description: "Submits the authorization code pasted by the user for a CLI-backed subscription sign-in session.",
			Returns:     "Updated auth session state.",
			Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
		}, h.submitAuthCode)
		httpkit.Register(writes, httpkit.Operation{
			ID: "cancelProviderAuthSession", Method: http.MethodDelete, Path: providerPath + "/auth-sessions/{sessionId}", Tag: "Providers",
			Summary:     "Cancel an LLM subscription sign-in session",
			Description: "Cancels an in-flight subscription sign-in session.",
			Status:      http.StatusNoContent,
			Returns:     "Auth session cancelled.",
			Errors:      []int{http.StatusNotFound},
		}, h.cancelAuthSession)
	}
}

type startLLMAuthSessionRequest struct {
	ProviderPath
	Body *StartLLMAuthSessionInput
}

func (h *providerHandlers) startAuthSession(ctx context.Context, in *startLLMAuthSessionRequest) (*httpkit.Created[LLMAuthSession], error) {
	providerID := in.Provider
	entry, ok := provider.FindLLMCatalogEntry(providerID)
	if !ok || entry.Method != "subscription" {
		return nil, httpkit.FailureNotFound.Problem()
	}
	if entry.LocalOnly && !isDirectLoopback(httpkit.HTTPRequest(ctx)) {
		return nil, httpkit.FailureLocalServerOnly.Problem()
	}
	var input StartLLMAuthSessionInput
	if in.Body != nil {
		input = *in.Body
	}
	name := httpkit.Trimmed(input.Name)
	if name != "" && (!llm.ValidName(name) || utf8.RuneCountInString(name) > 100) {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"name": "invalid"})
	}

	p := middleware.PrincipalFrom(ctx)
	connectionID := httpkit.Trimmed(input.ConnectionId)
	if connectionID != "" {
		if !llm.ValidID(connectionID) {
			return nil, httpkit.Invalid(httpkit.FieldErrors{"connection_id": "invalid"})
		}
		if _, err := h.findOwnedConnection(ctx, p.User.ID, providerID, connectionID); err != nil {
			return nil, failLLMConnection(err)
		}
	} else {
		connectionID = nanoid.New()
		if name == "" {
			name = entry.Name
		}
	}

	// Browsers always send the dashboard's origin with this request, so ChatGPT's
	// tab can end on the dashboard. Other clients get a plain message instead.
	var returnURL string
	if origin := httpkit.HTTPRequest(ctx).Header.Get("Origin"); origin != "" {
		returnURL = origin + signInReturnPath
	}

	var checkSession func(context.Context) error
	if h.Identity != nil {
		checkSession = func(ctx context.Context) error { return h.Identity.CheckSession(ctx, p) }
	}

	session, err := h.AuthSessions.Start(p, authsessions.Provider{
		ID: entry.ID, Name: entry.Name, SignInLabel: entry.SignInLabel,
	}, connectionID, func(ctx context.Context, handle *authsessions.AuthSessionHandle) error {
		if entry.ID != llm.ProviderChatGPT {
			_, err := h.LLM.ConnectCLI(ctx, p.User.ID, llm.CLIConnectInput{
				ID:         connectionID,
				Name:       name,
				Provider:   entry.ID,
				BeforeSave: checkSession,
				Prompt: func(ctx context.Context, address string) (string, error) {
					if err := handle.PublishURL(ctx, address, true); err != nil {
						return "", err
					}
					return handle.WaitCode(ctx)
				},
			})
			if err != nil && !errors.Is(err, context.Canceled) && h.Logger != nil {
				h.Logger.Warnw("connect subscription via API", "provider", entry.ID, "error", err)
			}
			return err
		}
		_, err := h.LLM.ConnectChatGPTWithOptions(ctx, p.User.ID, llm.ChatGPTConnectInput{
			ID:         connectionID,
			Name:       name,
			BeforeSave: checkSession,
			ReturnURL:  returnURL,
			Open: func(ctx context.Context, address string) error {
				if !authsessions.ValidOpenAIAuthorizeURL(address) {
					return llm.ErrProviderUnavailable
				}
				return handle.PublishURL(ctx, address, false)
			},
		})
		return err
	})
	if err != nil {
		if errors.Is(err, authsessions.ErrAuthSessionBusy) {
			return nil, httpkit.FailureAuthSessionBusy.Problem()
		}
		return nil, httpkit.FailureInternalError.Problem()
	}
	view := authSessionView(session)
	return httpkit.NewResource(providersPath+"/"+providerID+"/auth-sessions/"+view.Id, view), nil
}

func (h *providerHandlers) getAuthSession(ctx context.Context, in *LLMAuthSessionPath) (*httpkit.Response[LLMAuthSession], error) {
	providerID := in.Provider
	sessionID := in.SessionID
	entry, ok := provider.FindLLMCatalogEntry(providerID)
	if !ok || (entry.LocalOnly && !isDirectLoopback(httpkit.HTTPRequest(ctx))) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	session, found := h.AuthSessions.Read(middleware.PrincipalFrom(ctx), providerID, sessionID)
	if !found {
		return nil, httpkit.FailureNotFound.Problem()
	}
	return httpkit.Respond(authSessionView(session)), nil
}

type submitLLMAuthCodeRequest struct {
	LLMAuthSessionPath
	Body SubmitLLMAuthCodeInput
}

func (h *providerHandlers) submitAuthCode(ctx context.Context, in *submitLLMAuthCodeRequest) (*httpkit.Response[LLMAuthSession], error) {
	providerID := in.Provider
	sessionID := in.SessionID
	code := strings.TrimSpace(in.Body.Code)
	if code == "" {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"code": "required"})
	}
	session, found, accepted := h.AuthSessions.SubmitCode(middleware.PrincipalFrom(ctx), providerID, sessionID, code)
	if !found {
		return nil, httpkit.FailureNotFound.Problem()
	}
	if !accepted {
		return nil, httpkit.FailureAuthCodeNotExpected.Problem()
	}
	return httpkit.Respond(authSessionView(session)), nil
}

func (h *providerHandlers) cancelAuthSession(ctx context.Context, in *LLMAuthSessionPath) (*httpkit.NoContent, error) {
	if !h.AuthSessions.CancelAttempt(middleware.PrincipalFrom(ctx), in.Provider, in.SessionID) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	return nil, nil
}

func isDirectLoopback(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	for name := range r.Header {
		lower := strings.ToLower(name)
		if lower == "forwarded" || strings.HasPrefix(lower, "x-forwarded-") {
			return false
		}
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

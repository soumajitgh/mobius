// Package chatgpt implements the public Sign in with ChatGPT flow for local Mobius clients.
package chatgpt

import (
	"net/http"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

const (
	issuer         = "https://auth.openai.com"
	authorizeURL   = issuer + "/api/accounts/authorize"
	tokenURL       = issuer + "/api/accounts/oauth/token"
	revokeURL      = issuer + "/api/accounts/oauth/revoke"
	jwksURL        = issuer + "/.well-known/jwks.json"
	resource       = "https://api.openai.com/v1"
	dynamicClient  = "dynamic_agent_client"
	requestedScope = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
	responseLimit  = 1 << 20
)

type Client struct {
	http *http.Client
}

var _ llm.ChatGPTAuthenticator = (*Client)(nil)

func New(transport http.RoundTripper) *Client {
	return &Client{http: &http.Client{
		Transport: transport,
		Timeout:   4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

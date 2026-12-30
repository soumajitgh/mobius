// Package providers validates LLM credentials with their issuing services.
package providers

import (
	"net/http"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

type Validator struct {
	client *http.Client
}

var _ llm.APIKeyValidator = (*Validator)(nil)

func NewValidator(transport http.RoundTripper) *Validator {
	return &Validator{client: &http.Client{
		Transport: transport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

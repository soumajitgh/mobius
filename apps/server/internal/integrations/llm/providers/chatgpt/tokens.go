package chatgpt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

type tokenResponse struct {
	AccessToken       string          `json:"access_token"`
	RefreshToken      string          `json:"refresh_token"`
	IDToken           string          `json:"id_token"`
	TokenType         string          `json:"token_type"`
	Scope             *string         `json:"scope"`
	ExpiresIn         int64           `json:"expires_in"`
	EarliestRefreshAt json.RawMessage `json:"earliest_refresh_at"`
}

func (c *Client) exchange(ctx context.Context, auth authorization, redirect, verifier, nonce string) (llm.OAuthTokens, error) {
	result, err := c.requestTokens(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {auth.clientID},
		"code":          {auth.code},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
		"resource":      {resource},
	})
	if err != nil {
		return llm.OAuthTokens{}, err
	}
	identity, err := c.verifyIdentity(ctx, result.IDToken, auth.clientID, nonce)
	if err != nil {
		return llm.OAuthTokens{}, err
	}
	return result.session(llm.OAuthTokens{
		ClientID: auth.clientID,
		Subject:  identity.Subject,
		Email:    identity.Email,
		IDToken:  result.IDToken,
	})
}

func (c *Client) Refresh(ctx context.Context, current llm.OAuthTokens) (llm.OAuthTokens, error) {
	if !llm.ValidToken(current.ClientID) || current.ClientID == dynamicClient || !llm.ValidToken(current.RefreshToken) {
		return llm.OAuthTokens{}, llm.ErrChatGPTSignInRequired
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	result, err := c.requestTokens(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {current.ClientID},
		"refresh_token": {current.RefreshToken},
		"resource":      {resource},
	})
	if err != nil {
		return llm.OAuthTokens{}, err
	}
	if result.IDToken != "" {
		identity, err := c.verifyIdentity(ctx, result.IDToken, current.ClientID, "")
		if err != nil {
			return llm.OAuthTokens{}, err
		}
		if identity.Subject != current.Subject {
			return llm.OAuthTokens{}, llm.ErrConnectionConflict
		}
		current.IDToken, current.Email = result.IDToken, identity.Email
	}
	return result.session(current)
}

func (result tokenResponse) session(identity llm.OAuthTokens) (llm.OAuthTokens, error) {
	if result.Scope != nil {
		identity.Scope = *result.Scope
	}
	if !llm.HasChatGPTPlan(identity.Scope) {
		return llm.OAuthTokens{}, llm.ErrChatGPTPlanPermission
	}
	earliest, err := refreshTime(result.EarliestRefreshAt)
	if err != nil || !strings.EqualFold(result.TokenType, "Bearer") || !llm.ValidToken(result.AccessToken) ||
		!llm.ValidToken(result.RefreshToken) || result.ExpiresIn <= 0 || result.ExpiresIn > 86400 {
		return llm.OAuthTokens{}, llm.ErrProviderUnavailable
	}
	identity.AccessToken = result.AccessToken
	identity.RefreshToken = result.RefreshToken
	identity.ExpiresAt = time.Now().UTC().Add(time.Duration(result.ExpiresIn) * time.Second)
	identity.EarliestRefreshAt = earliest
	return identity, nil
}

func refreshTime(raw json.RawMessage) (time.Time, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}, nil
	}
	var seconds int64
	if err := json.Unmarshal(raw, &seconds); err == nil && seconds >= 0 {
		if seconds == 0 {
			return time.Time{}, nil
		}
		return time.Unix(seconds, 0).UTC(), nil
	}
	var stamp time.Time
	if json.Unmarshal(raw, &stamp) != nil || stamp.IsZero() {
		return time.Time{}, errors.New("invalid ChatGPT refresh time")
	}
	return stamp, nil
}

func (c *Client) requestTokens(ctx context.Context, form url.Values) (tokenResponse, error) {
	resp, err := c.post(ctx, tokenURL, form)
	if err != nil {
		return tokenResponse{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil || len(body) > responseLimit {
		return tokenResponse{}, llm.ErrProviderUnavailable
	}
	defer clear(body)
	if resp.StatusCode != http.StatusOK {
		var failure struct {
			Code   string `json:"error"`
			Reason string `json:"error_reason"`
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && json.Unmarshal(body, &failure) == nil &&
			(unusableGrant(failure.Code) || unusableGrant(failure.Reason)) {
			return tokenResponse{}, llm.ErrChatGPTSignInRequired
		}
		return tokenResponse{}, llm.ErrProviderUnavailable
	}
	var result tokenResponse
	if json.Unmarshal(body, &result) != nil {
		return tokenResponse{}, llm.ErrProviderUnavailable
	}
	return result, nil
}

func unusableGrant(code string) bool {
	switch code {
	case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired",
		"refresh_token_invalidated", "refresh_token_reused":
		return true
	default:
		return false
	}
}

func (c *Client) Revoke(ctx context.Context, current llm.OAuthTokens) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	form := url.Values{
		"client_id":       {current.ClientID},
		"token":           {current.RefreshToken},
		"token_type_hint": {"refresh_token"},
	}
	for attempt := range 2 {
		resp, err := c.post(ctx, revokeURL, form)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
				break
			}
		}
		if attempt == 0 {
			select {
			case <-time.After(100 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return llm.ErrProviderUnavailable
}

func (c *Client) post(ctx context.Context, endpoint string, form url.Values) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, llm.ErrProviderUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, llm.ErrProviderUnavailable
	}
	return resp, nil
}

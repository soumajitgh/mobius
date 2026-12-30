package chatgpt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

const callbackPath = "/auth/callback"

var (
	ErrDenied          = errors.New("ChatGPT authorization was denied")
	ErrInvalidCallback = errors.New("invalid ChatGPT authorization callback")
)

type authorization struct {
	code     string
	clientID string
	err      error
}

func (c *Client) SignIn(ctx context.Context, hostID string, previous *llm.OAuthTokens, open llm.BrowserOpener, returnURL string) (llm.OAuthTokens, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	clientID := dynamicClient
	if previous != nil {
		clientID = previous.ClientID
	}
	for attempt := range 2 {
		next, issuedClientID, err := c.authorize(ctx, hostID, clientID, open, returnURL)
		if err == nil {
			if previous != nil && (next.Subject != previous.Subject || next.ClientID != previous.ClientID) {
				return llm.OAuthTokens{}, llm.ErrConnectionConflict
			}
			return next, nil
		}
		if attempt == 0 && clientID == dynamicClient && issuedClientID != "" && errors.Is(err, llm.ErrChatGPTSignInRequired) {
			clientID = issuedClientID
			continue
		}
		return llm.OAuthTokens{}, err
	}
	return llm.OAuthTokens{}, llm.ErrChatGPTSignInRequired
}

func (c *Client) authorize(ctx context.Context, hostID, clientID string, open llm.BrowserOpener, returnURL string) (llm.OAuthTokens, string, error) {
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return llm.OAuthTokens{}, "", err
	}
	defer listener.Close()
	host := listener.Addr().String()
	redirect := "http://" + host + callbackPath
	state, nonce, verifier := randomValue(), randomValue(), randomValue()
	challenge := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id":             {clientID},
		"ext_agent_host_id":     {hostID},
		"response_type":         {"code"},
		"redirect_uri":          {redirect},
		"scope":                 {requestedScope},
		"resource":              {resource},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	if clientID == dynamicClient {
		query.Set("agent_name_hint", "Mobius")
	}
	callback := make(chan authorization, 1)
	server := &http.Server{
		Handler:           callbackHandler(host, state, clientID, returnURL, callback),
		ReadHeaderTimeout: 3 * time.Second,
		WriteTimeout:      3 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	defer server.Close()
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	if err := open(ctx, authorizeURL+"?"+query.Encode()); err != nil {
		return llm.OAuthTokens{}, "", errors.New("could not open ChatGPT authorization")
	}
	select {
	case result := <-callback:
		if result.err != nil {
			return llm.OAuthTokens{}, "", result.err
		}
		session, err := c.exchange(ctx, result, redirect, verifier, nonce)
		return session, result.clientID, err
	case <-served:
		return llm.OAuthTokens{}, "", errors.New("ChatGPT callback listener stopped")
	case <-ctx.Done():
		return llm.OAuthTokens{}, "", ctx.Err()
	}
}

func callbackHandler(host, state, requestedClient, returnURL string, completed chan<- authorization) http.Handler {
	var consumed atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.Host != host || r.Method != http.MethodGet || r.URL.Path != callbackPath {
			http.NotFound(w, r)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query["state"]) != 1 || subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid authorization state.", http.StatusBadRequest)
			return
		}
		if !consumed.CompareAndSwap(false, true) {
			http.Error(w, "This authorization callback was already received.", http.StatusConflict)
			return
		}
		result := readAuthorization(query, requestedClient)
		if returnURL != "" {
			http.Redirect(w, r, returnURL, http.StatusSeeOther)
		} else if result.err != nil {
			http.Error(w, "ChatGPT authorization did not complete. Return to Mobius.", http.StatusBadRequest)
		} else {
			io.WriteString(w, "Authorization received. Return to Mobius to see the result.")
		}
		_ = http.NewResponseController(w).Flush()
		completed <- result
	})
}

func readAuthorization(query url.Values, requestedClient string) authorization {
	if query.Get("error") != "" {
		return authorization{err: ErrDenied}
	}
	if len(query["code"]) != 1 || len(query["client_id"]) > 1 || !llm.ValidToken(query.Get("code")) {
		return authorization{err: ErrInvalidCallback}
	}
	clientID := query.Get("client_id")
	if requestedClient != dynamicClient {
		if clientID != "" && clientID != requestedClient {
			return authorization{err: ErrInvalidCallback}
		}
		clientID = requestedClient
	}
	if !llm.ValidToken(clientID) || clientID == dynamicClient {
		return authorization{err: ErrInvalidCallback}
	}
	return authorization{code: query.Get("code"), clientID: clientID}
}

func randomValue() string {
	var raw [32]byte
	rand.Read(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

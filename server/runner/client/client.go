// Package client is the control-plane client for the private Runner API.
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/soumajitgh/mobius/server/runner/protocol"
)

const maxResponseBytes = 8 << 10

var (
	ErrTransport = errors.New("Runner connection failed")
	ErrProtocol  = errors.New("invalid Runner response")
	ErrNotReady  = errors.New("Runner is not ready")
	ErrIdentity  = errors.New("Runner identity mismatch")
)

type Client struct {
	http   *http.Client
	origin string
	token  string
}

// New accepts only a numeric address supplied by a trusted Sandbox provider.
// Callers must never use destinations obtained from public API input.
func New(endpoint netip.AddrPort, token string, timeout time.Duration) (*Client, error) {
	addr := endpoint.Addr()
	if !endpoint.IsValid() || endpoint.Port() == 0 || addr.Zone() != "" ||
		(!addr.IsGlobalUnicast() && !addr.IsLoopback()) {
		return nil, fmt.Errorf("invalid Runner endpoint")
	}
	if !protocol.ValidToken(token) {
		return nil, fmt.Errorf("invalid Runner credential")
	}
	if timeout <= 0 {
		return nil, fmt.Errorf("Runner request timeout must be positive")
	}
	transport := &http.Transport{
		DialContext:            (&net.Dialer{Timeout: timeout}).DialContext,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: maxResponseBytes,
	}
	return &Client{
		http: &http.Client{
			Timeout: timeout, Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		origin: "http://" + endpoint.String(),
		token:  token,
	}, nil
}

func (c *Client) Health(ctx context.Context) error {
	return c.status(ctx, protocol.HealthPath, protocol.Healthy)
}

func (c *Client) Ready(ctx context.Context) error {
	return c.status(ctx, protocol.ReadyPath, protocol.Ready)
}

func (c *Client) Info(ctx context.Context) (protocol.Info, error) {
	var info protocol.Info
	status, body, err := c.get(ctx, protocol.InfoPath)
	if err != nil {
		return info, err
	}
	if status != http.StatusOK {
		return info, responseError(status, body)
	}
	if json.Unmarshal(body, &info) != nil ||
		info.SandboxID == "" || info.Generation <= 0 || info.RunnerVersion == "" || info.APIVersion == "" {
		return protocol.Info{}, ErrProtocol
	}
	return info, nil
}

func (c *Client) Verify(ctx context.Context, sandboxID string, generation int64) error {
	_, err := c.VerifyInfo(ctx, sandboxID, generation)
	return err
}

func (c *Client) VerifyInfo(ctx context.Context, sandboxID string, generation int64) (protocol.Info, error) {
	info, err := c.Info(ctx)
	if err != nil {
		return protocol.Info{}, err
	}
	if info.APIVersion != protocol.APIVersion {
		return protocol.Info{}, fmt.Errorf("%w: incompatible API version", ErrProtocol)
	}
	if info.SandboxID != sandboxID || info.Generation != generation {
		return protocol.Info{}, ErrIdentity
	}
	return info, nil
}

func (c *Client) status(ctx context.Context, path, want string) error {
	status, body, err := c.get(ctx, path)
	if err != nil {
		return err
	}
	var value protocol.Status
	if path == protocol.ReadyPath && status == http.StatusServiceUnavailable {
		if json.Unmarshal(body, &value) == nil && value.Status == protocol.NotReady {
			return ErrNotReady
		}
		return ErrProtocol
	}
	if status != http.StatusOK {
		return responseError(status, body)
	}
	if json.Unmarshal(body, &value) != nil || value.Status != want {
		return ErrProtocol
	}
	return nil
}

type ResponseError struct {
	Status int
	Code   string
}

func (e *ResponseError) Error() string {
	return fmt.Sprintf("Runner returned HTTP %d", e.Status)
}

func responseError(status int, body []byte) error {
	var response protocol.ErrorResponse
	if json.Unmarshal(body, &response) != nil || response.Error.Code == "" || response.Error.Message == "" {
		return fmt.Errorf("%w: unexpected HTTP %d", ErrProtocol, status)
	}
	return &ResponseError{Status: status, Code: response.Error.Code}
}

func (c *Client) get(ctx context.Context, path string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.origin+path, nil)
	if err != nil {
		return 0, nil, ErrProtocol
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	return do(req, c.http)
}

func do(req *http.Request, client *http.Client) (int, []byte, error) {
	ctx := req.Context()
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrTransport, err)
	}
	defer resp.Body.Close()

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return 0, nil, fmt.Errorf("%w: unexpected content type (HTTP %d)", ErrProtocol, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return 0, nil, fmt.Errorf("%w: %w", ErrTransport, err)
		}
		return 0, nil, ErrProtocol
	}
	if len(body) > maxResponseBytes {
		return 0, nil, ErrProtocol
	}
	return resp.StatusCode, body, nil
}

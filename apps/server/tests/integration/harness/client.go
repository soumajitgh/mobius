package harness

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
)

// Problem matches Mobius's RFC 9457 application/problem+json payload.
type Problem struct {
	Type   string            `json:"type"`
	Title  string            `json:"title"`
	Status int               `json:"status"`
	Code   string            `json:"code"`
	Fields map[string]string `json:"fields,omitempty"`
}

// Client is an immutable, chainable HTTP test client bound to an App server.
type Client struct {
	http    *http.Client
	baseURL string
	bearer  string
	headers map[string]string
}

func newClient(hc *http.Client, baseURL string) *Client {
	return &Client{
		http:    hc,
		baseURL: strings.TrimRight(baseURL, "/"),
		headers: map[string]string{
			"User-Agent": "mobius-integration-test/1.0",
		},
	}
}

func (c *Client) clone() *Client {
	cp := *c
	cp.headers = maps.Clone(c.headers)
	if cp.headers == nil {
		cp.headers = map[string]string{}
	}
	return &cp
}

// WithBearer returns a copy of Client that sends Authorization: Bearer <token>.
func (c *Client) WithBearer(token string) *Client {
	cp := c.clone()
	cp.bearer = token
	return cp
}

// WithHeader returns a copy of Client with the given header set.
func (c *Client) WithHeader(key, value string) *Client {
	cp := c.clone()
	cp.headers[key] = value
	return cp
}

// WithHeaders returns a copy of Client with all provided headers set.
func (c *Client) WithHeaders(headers map[string]string) *Client {
	cp := c.clone()
	maps.Copy(cp.headers, headers)
	return cp
}

// WithIdempotencyKey returns a copy of Client sending Idempotency-Key.
func (c *Client) WithIdempotencyKey(key string) *Client {
	return c.WithHeader("Idempotency-Key", key)
}

// WithClientPlatform returns a copy of Client sending X-Client-Platform.
func (c *Client) WithClientPlatform(platform string) *Client {
	return c.WithHeader("X-Client-Platform", platform)
}

// WithoutRedirects returns a copy of Client that does not follow HTTP redirects.
func (c *Client) WithoutRedirects() *Client {
	cp := c.clone()
	hc := *c.http
	hc.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	cp.http = &hc
	return cp
}

func (c *Client) Get(t *testing.T, path string) *Response {
	t.Helper()
	return c.Do(t, http.MethodGet, path, nil)
}

func (c *Client) Post(t *testing.T, path string, body any) *Response {
	t.Helper()
	return c.Do(t, http.MethodPost, path, body)
}

func (c *Client) Put(t *testing.T, path string, body any) *Response {
	t.Helper()
	return c.Do(t, http.MethodPut, path, body)
}

func (c *Client) Patch(t *testing.T, path string, body any) *Response {
	t.Helper()
	return c.Do(t, http.MethodPatch, path, body)
}

func (c *Client) Delete(t *testing.T, path string) *Response {
	t.Helper()
	return c.Do(t, http.MethodDelete, path, nil)
}

func (c *Client) Options(t *testing.T, path string) *Response {
	t.Helper()
	return c.Do(t, http.MethodOptions, path, nil)
}

// Do encodes body as JSON (unless nil, string, or []byte) and sends an HTTP request.
func (c *Client) Do(t *testing.T, method, path string, body any) *Response {
	t.Helper()

	var reader io.Reader
	var contentType string
	switch v := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(v)
		contentType = "application/json"
	case []byte:
		reader = bytes.NewReader(v)
		contentType = "application/json"
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %s %s body: %v", method, path, err)
		}
		reader = bytes.NewReader(raw)
		contentType = "application/json"
	}
	return c.DoRaw(t, method, path, contentType, reader)
}

// DoRaw sends an HTTP request with an explicit Content-Type and body stream.
func (c *Client) DoRaw(t *testing.T, method, path, contentType string, body io.Reader) *Response {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), method, c.baseURL+path, body)
	if err != nil {
		t.Fatalf("build request %s %s: %v", method, path, err)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if contentType != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.bearer != "" && req.Header.Get("Authorization") == "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatalf("execute %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body for %s %s: %v", method, path, err)
	}
	return &Response{
		Method:     method,
		Path:       path,
		StatusCode: resp.StatusCode,
		Header:     resp.Header.Clone(),
		Body:       raw,
	}
}

// Response captures an HTTP response for fluent assertions and decoding.
type Response struct {
	Method     string
	Path       string
	StatusCode int
	Header     http.Header
	Body       []byte
}

// ExpectStatus fails the test if the response status does not equal want.
func (r *Response) ExpectStatus(t *testing.T, want int) *Response {
	t.Helper()
	if r.StatusCode != want {
		t.Fatalf("%s %s: status = %d, want %d; body = %s", r.Method, r.Path, r.StatusCode, want, string(r.Body))
	}
	return r
}

// ExpectHeader fails the test if header key does not equal want.
func (r *Response) ExpectHeader(t *testing.T, key, want string) *Response {
	t.Helper()
	if got := r.Header.Get(key); got != want {
		t.Fatalf("%s %s: header %s = %q, want %q", r.Method, r.Path, key, got, want)
	}
	return r
}

// ExpectHeaderPresent fails the test if header key is empty.
func (r *Response) ExpectHeaderPresent(t *testing.T, key string) *Response {
	t.Helper()
	if got := r.Header.Get(key); got == "" {
		t.Fatalf("%s %s: expected non-empty header %s", r.Method, r.Path, key)
	}
	return r
}

// DecodeData decodes Mobius's standard {"data": ...} envelope into dst.
func (r *Response) DecodeData(t *testing.T, dst any) *Response {
	t.Helper()
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(r.Body, &envelope); err != nil {
		t.Fatalf("%s %s: decode envelope: %v; body = %s", r.Method, r.Path, err, string(r.Body))
	}
	if len(envelope.Data) == 0 {
		t.Fatalf("%s %s: missing data field in envelope; body = %s", r.Method, r.Path, string(r.Body))
	}
	if err := json.Unmarshal(envelope.Data, dst); err != nil {
		t.Fatalf("%s %s: decode data into %T: %v; data = %s", r.Method, r.Path, dst, err, string(envelope.Data))
	}
	return r
}

// ExpectProblem verifies an RFC 9457 Problem Details response and returns it.
func (r *Response) ExpectProblem(t *testing.T, wantStatus int, wantCode string) Problem {
	t.Helper()
	r.ExpectStatus(t, wantStatus)
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
		t.Fatalf("%s %s: Content-Type = %q, want application/problem+json; body = %s", r.Method, r.Path, ct, string(r.Body))
	}
	var p Problem
	if err := json.Unmarshal(r.Body, &p); err != nil {
		t.Fatalf("%s %s: decode problem: %v; body = %s", r.Method, r.Path, err, string(r.Body))
	}
	if p.Status != wantStatus {
		t.Fatalf("%s %s: problem.status = %d, want %d; body = %s", r.Method, r.Path, p.Status, wantStatus, string(r.Body))
	}
	if wantCode != "" && p.Code != wantCode {
		t.Fatalf("%s %s: problem.code = %q, want %q; body = %s", r.Method, r.Path, p.Code, wantCode, string(r.Body))
	}
	return p
}

// ExpectInvalid verifies a 400 invalid_input response whose field errors are
// exactly fields.
func (r *Response) ExpectInvalid(t *testing.T, fields map[string]string) {
	t.Helper()
	p := r.ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	if !maps.Equal(p.Fields, fields) {
		t.Fatalf("%s %s: problem.fields = %v, want %v", r.Method, r.Path, p.Fields, fields)
	}
}

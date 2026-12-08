// Package opencode implements the subset of the 2.4.5 loopback API used by the runner.
package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

type Client struct{ Origin, Password string }

var transport = &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c Client) call(ctx context.Context, method, path string, in, out any) error {
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Origin+path, &body)
	if err != nil {
		return err
	}
	req.SetBasicAuth("opencode", c.Password)
	req.Header.Set("Content-Type", "application/json")
	res, err := transport.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("OpenCode %s %s returned %d", method, path, res.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
	}
	return nil
}
func (c Client) Health(ctx context.Context) error { return c.call(ctx, "GET", "/api/info", nil, nil) }
func (c Client) CreateSession(ctx context.Context, agent, provider, model string) (string, error) {
	var result struct{ Data struct{ ID string } }
	err := c.call(ctx, "POST", "/api/session", map[string]any{"agent": agent, "model": map[string]string{"providerID": provider, "id": model}}, &result)
	if err == nil && result.Data.ID == "" {
		err = errors.New("OpenCode returned an empty session ID")
	}
	return result.Data.ID, err
}
func (c Client) AbortSession(ctx context.Context, id string) error {
	return c.call(ctx, "POST", "/api/session/"+url.PathEscape(id)+"/interrupt", nil, nil)
}
func (c Client) SendPrompt(ctx context.Context, id, prompt string) error {
	return c.call(ctx, "POST", "/api/session/"+url.PathEscape(id)+"/prompt", map[string]string{"text": prompt}, nil)
}
func (c Client) Wait(ctx context.Context, id string) error {
	path := "/api/session/" + url.PathEscape(id)
	if err := c.call(ctx, "POST", "/api/experimental/session/"+url.PathEscape(id)+"/wait", nil, nil); err != nil {
		return err
	}
	var result struct{ Data struct{ Outcome string } }
	if err := c.call(ctx, "GET", path, nil, &result); err != nil {
		return err
	}
	if result.Data.Outcome != "succeeded" {
		return errors.New("OpenCode did not finish the builder turn successfully")
	}
	return nil
}

// LastReply returns only final assistant text. Tool traces and reasoning can
// contain repository data and must not be forwarded to the control plane.
func (c Client) LastReply(ctx context.Context, id string) (string, error) {
	messages, err := c.GetMessages(ctx, id, url.Values{"type": {"assistant"}, "order": {"desc"}, "limit": {"1"}})
	if err != nil {
		return "", err
	}
	if len(messages) != 1 {
		return "", errors.New("missing builder reply")
	}
	var text bytes.Buffer
	for _, part := range messages[0].Content {
		if part.Type == "text" {
			text.WriteString(part.Text)
		}
	}
	if text.Len() > 4000 {
		return "", errors.New("builder handoff exceeded 4000 bytes")
	}
	return text.String(), nil
}

type Message struct {
	ID, Type string
	Content  []struct{ Type, Text string }
}

func (c Client) GetMessages(ctx context.Context, id string, filters url.Values) ([]Message, error) {
	var result struct{ Data []Message }
	err := c.call(ctx, "GET", "/api/session/"+url.PathEscape(id)+"/message?"+filters.Encode(), nil, &result)
	return result.Data, err
}

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/soumajitgh/mobius/server/runner/protocol"
)

func (c *Client) InitializeAgent(ctx context.Context) (protocol.Capabilities, error) {
	var out protocol.Capabilities
	err := c.agentRequest(ctx, http.MethodPost, protocol.AgentInitializePath, nil, &out, http.StatusOK, true)
	if err == nil && out.ProtocolVersion != 1 {
		err = ErrProtocol
	}
	return out, err
}

func (c *Client) AgentStatus(ctx context.Context) (protocol.AgentStatus, error) {
	var out protocol.AgentStatus
	err := c.agentRequest(ctx, http.MethodGet, protocol.AgentStatusPath, nil, &out, http.StatusOK, false)
	return out, err
}

func (c *Client) Capabilities(ctx context.Context) (protocol.Capabilities, error) {
	var out protocol.Capabilities
	err := c.agentRequest(ctx, http.MethodGet, protocol.CapabilitiesPath, nil, &out, http.StatusOK, false)
	return out, err
}

func (c *Client) CreateSession(ctx context.Context) (protocol.Session, error) {
	var out protocol.Session
	err := c.agentRequest(ctx, http.MethodPost, protocol.SessionPath, nil, &out, http.StatusOK, true)
	if err == nil && !protocol.ValidID(out.NativeID) {
		err = ErrProtocol
	}
	return out, err
}

func (c *Client) ResumeSession(ctx context.Context, id string) (protocol.Session, error) {
	if !protocol.ValidID(id) {
		return protocol.Session{}, ErrProtocol
	}
	var out protocol.Session
	err := c.agentRequest(ctx, http.MethodPost, protocol.ResumePath, protocol.Session{NativeID: id}, &out, http.StatusOK, true)
	if err == nil && out.NativeID != id {
		err = ErrProtocol
	}
	return out, err
}

func (c *Client) StartTurn(ctx context.Context, input protocol.TurnRequest) (protocol.Turn, error) {
	var out protocol.Turn
	err := c.agentRequest(ctx, http.MethodPost, protocol.TurnsPath, input, &out, http.StatusAccepted, false)
	if err == nil && (out.TurnID != input.TurnID || out.AcceptedSequence == 0) {
		err = ErrProtocol
	}
	return out, err
}

func (c *Client) Turn(ctx context.Context, id string) (protocol.Turn, error) {
	if !protocol.ValidID(id) {
		return protocol.Turn{}, ErrProtocol
	}
	var out protocol.Turn
	err := c.agentRequest(ctx, http.MethodGet, protocol.TurnsPath+"/"+id, nil, &out, http.StatusOK, false)
	if err == nil && (out.TurnID != id || out.AcceptedSequence == 0) {
		err = ErrProtocol
	}
	return out, err
}

func (c *Client) InterruptTurn(ctx context.Context, id string) error {
	if !protocol.ValidID(id) {
		return ErrProtocol
	}
	return c.agentRequest(ctx, http.MethodPost, protocol.InterruptPath, protocol.InterruptRequest{TurnID: id},
		&protocol.Status{}, http.StatusAccepted, false)
}

func (c *Client) agentRequest(ctx context.Context, method, path string, input, out any, expected int, long bool) error {
	var payload []byte
	if input != nil {
		var err error
		payload, err = json.Marshal(input)
		if err != nil || len(payload) > protocol.MaxAgentRequestBytes {
			return ErrProtocol
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+path, bytes.NewReader(payload))
	if err != nil {
		return ErrProtocol
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *c.http
	if long {
		client.Timeout = max(client.Timeout, 35*time.Second)
	}
	status, body, err := do(req, &client)
	if err != nil {
		return err
	}
	if status != expected {
		return responseError(status, body)
	}
	if len(body) == 0 || body[0] != '{' || json.Unmarshal(body, out) != nil {
		return ErrProtocol
	}
	return nil
}

package acp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/server/runner/agent"
	"github.com/soumajitgh/mobius/server/runner/protocol"
)

type Client struct {
	conn   *sdk.ClientSideConnection
	writer *promptWriter
	cwd    string
	model  string
	caps   protocol.Capabilities
}

func New(in io.Writer, out io.Reader, cwd, model string, limit int, publish func(agent.Update)) *Client {
	ready := make(chan struct{})
	reader := &frameReader{input: bufio.NewReaderSize(out, 32<<10), limit: limit, ready: ready}
	writer := &promptWriter{output: in}
	conn := sdk.NewClientSideConnection(&callbacks{publish: publish}, writer, reader,
		sdk.WithByteBudget(2*limit), sdk.WithMaxInboundRequests(16), sdk.WithMaxQueuedNotifications(128))
	// The SDK can log raw protocol errors. Keep its diagnostics off the Runner log.
	conn.SetLogger(slog.New(slog.DiscardHandler))
	close(ready)
	return &Client{conn: conn, cwd: cwd, model: model, writer: writer}
}

func (c *Client) Initialize(ctx context.Context) (protocol.Capabilities, error) {
	response, err := c.conn.Initialize(ctx, sdk.InitializeRequest{ProtocolVersion: 1})
	if err != nil || response.ProtocolVersion != 1 {
		return protocol.Capabilities{}, agent.ErrProtocol
	}
	c.caps = protocol.Capabilities{
		ProtocolVersion: 1, LoadSession: response.AgentCapabilities.LoadSession,
		ResumeSession:  response.AgentCapabilities.SessionCapabilities.Resume != nil,
		ModelSelection: response.AgentCapabilities.SessionCapabilities.Options != nil,
	}
	return c.caps, nil
}

func (c *Client) CreateSession(ctx context.Context) (protocol.Session, error) {
	response, err := c.conn.NewSession(ctx, sdk.NewSessionRequest{Cwd: c.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		return protocol.Session{}, c.failure(err)
	}
	if !protocol.ValidID(string(response.SessionId)) {
		return protocol.Session{}, agent.ErrProtocol
	}
	if err := c.selectModel(ctx, response.SessionId, response.ConfigOptions); err != nil {
		return protocol.Session{}, err
	}
	return protocol.Session{NativeID: string(response.SessionId)}, nil
}

func (c *Client) ResumeSession(ctx context.Context, nativeID string) (protocol.Session, error) {
	var err error
	var options []sdk.SessionConfigOption
	switch {
	case c.caps.ResumeSession:
		var response sdk.ResumeSessionResponse
		response, err = c.conn.ResumeSession(ctx, sdk.ResumeSessionRequest{
			SessionId: sdk.SessionId(nativeID), Cwd: c.cwd, McpServers: []sdk.McpServer{},
		})
		options = response.ConfigOptions
	case c.caps.LoadSession:
		var response sdk.LoadSessionResponse
		response, err = c.conn.LoadSession(ctx, sdk.LoadSessionRequest{
			SessionId: sdk.SessionId(nativeID), Cwd: c.cwd, McpServers: []sdk.McpServer{},
		})
		options = response.ConfigOptions
	default:
		return protocol.Session{}, agent.ErrRejected
	}
	if err != nil {
		return protocol.Session{}, c.failure(err)
	}
	if err := c.selectModel(ctx, sdk.SessionId(nativeID), options); err != nil {
		return protocol.Session{}, err
	}
	return protocol.Session{NativeID: nativeID}, nil
}

func (c *Client) selectModel(ctx context.Context, id sdk.SessionId, options []sdk.SessionConfigOption) error {
	for _, option := range options {
		if option.Select == nil || option.Select.Id != "model" {
			continue
		}
		if string(option.Select.CurrentValue) == c.model {
			return nil
		}
		response, err := c.conn.SetSessionConfigOption(ctx, sdk.SetSessionConfigOptionRequest{
			ValueId: &sdk.SetSessionConfigOptionValueId{SessionId: id, ConfigId: "model", Value: sdk.SessionConfigValueId(c.model)},
		})
		if err == nil {
			for _, updated := range response.ConfigOptions {
				if updated.Select != nil && updated.Select.Id == "model" && string(updated.Select.CurrentValue) == c.model {
					return nil
				}
			}
		}
		break
	}
	return agent.ErrModelPolicy
}

func (c *Client) Prompt(ctx context.Context, nativeID string, content []protocol.Content, dispatched func()) (string, error) {
	blocks := make([]sdk.ContentBlock, 0, len(content))
	for _, item := range content {
		blocks = append(blocks, sdk.TextBlock(item.Text))
	}
	c.writer.mu.Lock()
	c.writer.sent = dispatched
	c.writer.mu.Unlock()
	defer func() {
		c.writer.mu.Lock()
		c.writer.sent = nil
		c.writer.mu.Unlock()
	}()
	response, err := c.conn.Prompt(ctx, sdk.PromptRequest{SessionId: sdk.SessionId(nativeID), Prompt: blocks})
	if err != nil {
		return "", c.failure(err)
	}
	if len(response.StopReason) == 0 || len(response.StopReason) > 128 {
		return "", agent.ErrProtocol
	}
	return string(response.StopReason), nil
}

func (c *Client) Cancel(ctx context.Context, nativeID string) error {
	if err := c.conn.Cancel(ctx, sdk.CancelNotification{SessionId: sdk.SessionId(nativeID)}); err != nil {
		return c.failure(err)
	}
	return nil
}

func (c *Client) Done() <-chan struct{} { return c.conn.Done() }

func (c *Client) failure(err error) error {
	select {
	case <-c.conn.Done():
		return agent.ErrProtocol
	default:
	}
	// SDK infrastructure errors can carry the internal-error code. Only
	// explicit semantic rejection codes certify that a peer rejected the action.
	var rpc *sdk.RequestError
	if errors.As(err, &rpc) {
		switch rpc.Code {
		case -32601, -32602, -32000, -32001:
			return agent.ErrRejected
		}
	}
	return agent.ErrProtocol
}

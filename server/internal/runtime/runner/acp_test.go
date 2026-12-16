package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
)

func TestInitializeACP(t *testing.T) {
	for _, test := range []struct {
		name    string
		version int
		wantErr string
	}{
		{name: "compatible", version: 1},
		{name: "incompatible", version: 2, wantErr: "unsupported protocol version 2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client, agent := net.Pipe()
			defer client.Close()
			defer agent.Close()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := agent.SetDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			agentResult := make(chan error, 1)
			go func() { agentResult <- replyToInitialize(agent, test.version) }()

			connection, _, caps, err := initializeACP(ctx, client, client, nil)
			if err := <-agentResult; err != nil {
				t.Fatal(err)
			}
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("initializeACP() = %v, want %q", err, test.wantErr)
				}
			} else if err != nil || connection == nil {
				t.Fatalf("initializeACP() = %v, %v, want a connection", connection, err)
			} else if !caps.Image || !caps.EmbeddedContext || caps.Audio {
				t.Fatalf("caps = %+v, want image & embedded_context true", caps)
			}
		})
	}
}

func replyToInitialize(agent net.Conn, version int) error {
	var request struct {
		JSONRPC string
		ID      json.RawMessage
		Method  string
		Params  struct {
			ProtocolVersion int
		}
	}
	if err := json.NewDecoder(agent).Decode(&request); err != nil {
		return err
	}
	if request.JSONRPC != "2.0" || request.Method != "initialize" || request.Params.ProtocolVersion != 1 {
		return fmt.Errorf("unexpected initialize request: %+v", request)
	}
	_, err := fmt.Fprintf(agent, "{\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"protocolVersion\":%d,\"agentCapabilities\":{\"promptCapabilities\":{\"image\":true,\"embeddedContext\":true}}}}\n", request.ID, version)
	return err
}

func TestDescribeIncludesDetails(t *testing.T) {
	err := acp.NewInternalError(map[string]string{"details": "Authentication failed."})
	if got := describe(err).Error(); got != "JSON-RPC error -32603: Internal error: Authentication failed." {
		t.Fatalf("describe() = %q", got)
	}
	plain := acp.NewInternalError(nil)
	if got := describe(plain).Error(); got != "JSON-RPC error -32603: Internal error" {
		t.Fatalf("describe(plain) = %q", got)
	}
}

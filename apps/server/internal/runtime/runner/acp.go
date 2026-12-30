package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/harness"
)

const (
	// harnessStartupTimeout bounds starting and initializing a harness.
	harnessStartupTimeout = 10 * time.Second
	harnessShutdownGrace  = 3 * time.Second
	// harnessAuthTimeout bounds signing in, which may refresh a token online.
	harnessAuthTimeout = 30 * time.Second
)

// acpProcess is an ACP server child with an initialized connection.
type acpProcess struct {
	conn *acp.Connection
	// agent names the harness, such as "OpenCode 2.4.5" or "Codex 2.14.1".
	agent        string
	capabilities protocol.PromptCapabilities
	exited       <-chan struct{}
	// stop ends the child, waits for it and releases its pipes.
	stop func()
}

// startACP starts an ACP server with argv in dir and initializes it. handler
// answers the agent's requests and notifications; nil refuses them all.
func startACP(ctx context.Context, argv []string, dir string, env []string, handler acp.MethodHandler) (*acpProcess, error) {
	processCtx, stopProcess := context.WithCancel(ctx)
	cmd := exec.CommandContext(processCtx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		stopProcess()
		return nil, fmt.Errorf("open harness stdin: %w", err)
	}
	stdout, childOutput, err := os.Pipe()
	if err != nil {
		stopProcess()
		_ = stdin.Close()
		return nil, fmt.Errorf("open harness stdout: %w", err)
	}
	cmd.Stdout = childOutput
	cmd.Cancel = stdin.Close
	cmd.WaitDelay = harnessShutdownGrace
	startErr := cmd.Start()
	// Only the child keeps the write end so ACP sees EOF if it exits.
	_ = childOutput.Close()
	if startErr != nil {
		stopProcess()
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("start harness ACP server: %w", startErr)
	}

	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	p := &acpProcess{exited: exited, stop: func() {
		stopProcess()
		<-exited
		_ = stdout.Close()
		_ = stdin.Close()
	}}

	startup, cancelStartup := context.WithTimeout(ctx, harnessStartupTimeout)
	p.conn, p.agent, p.capabilities, err = initializeACP(startup, stdin, stdout, handler)
	cancelStartup()
	if err != nil {
		p.stop()
		return nil, err
	}
	return p, nil
}

// initializeACP returns the connection, the agent's display name and version
// (such as "OpenCode 2.4.5" or "Codex 2.14.1"), and its advertised prompt
// capabilities. The title is preferred to the name, which may be a package name.
func initializeACP(ctx context.Context, stdin io.Writer, stdout io.Reader, handler acp.MethodHandler) (*acp.Connection, string, protocol.PromptCapabilities, error) {
	if handler == nil {
		handler = func(_ context.Context, method string, _ json.RawMessage) (any, *acp.RequestError) {
			return nil, acp.NewMethodNotFound(method)
		}
	}
	connection := acp.NewConnection(handler, stdin, stdout)
	connection.SetLogger(slog.New(slog.DiscardHandler))

	response, err := acp.SendRequest[acp.InitializeResponse](connection, ctx, acp.AgentMethodInitialize, acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersionNumber,
		ClientInfo:      &acp.Implementation{Name: "mobius-runner", Version: "dev"},
	})
	if err != nil {
		var rpcError *acp.RequestError
		if errors.As(err, &rpcError) {
			return nil, "", protocol.PromptCapabilities{}, fmt.Errorf("initialize harness ACP: JSON-RPC error %d", rpcError.Code)
		}
		return nil, "", protocol.PromptCapabilities{}, fmt.Errorf("initialize harness ACP: %w", err)
	}
	if response.ProtocolVersion != acp.ProtocolVersionNumber {
		return nil, "", protocol.PromptCapabilities{}, fmt.Errorf("initialize harness ACP: unsupported protocol version %d", response.ProtocolVersion)
	}
	var agent string
	if info := response.AgentInfo; info != nil {
		name := info.Name
		if info.Title != nil && strings.TrimSpace(*info.Title) != "" {
			name = *info.Title
		}
		agent = strings.TrimSpace(name + " " + info.Version)
	}
	caps := protocol.PromptCapabilities{
		Image:           response.AgentCapabilities.PromptCapabilities.Image,
		Audio:           response.AgentCapabilities.PromptCapabilities.Audio,
		EmbeddedContext: response.AgentCapabilities.PromptCapabilities.EmbeddedContext,
	}
	return connection, agent, caps, nil
}

// authenticate signs in to a harness that needs it before it opens a session.
func authenticate(ctx context.Context, conn *acp.Connection, setup harness.Session) error {
	if setup.AuthMethod == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, harnessAuthTimeout)
	defer cancel()
	_, err := acp.SendRequest[json.RawMessage](conn, ctx, acp.AgentMethodAuthenticate, map[string]string{"methodId": setup.AuthMethod})
	if err == nil {
		return nil
	}
	// A harness that exited or took too long says nothing about the sign-in. The
	// connection reports those as request errors too.
	select {
	case <-ctx.Done():
	case <-conn.Done():
	default:
		if setup.AuthError != nil {
			return setup.AuthError
		}
	}
	return fmt.Errorf("sign in to the harness: %w", describe(err))
}

// selectModelAndThinking selects the session's model, then the thinking level
// when one is set: the levels a harness offers depend on the model.
func selectModelAndThinking(ctx context.Context, conn *acp.Connection, session, model, thinking string) error {
	if err := selectModel(ctx, conn, session, model); err != nil || thinking == "" {
		return err
	}
	return setOption(ctx, conn, session, "thought_level", thinking)
}

// selectModel selects the session's model through the model config option,
// or through session/set_model for harnesses that offer only that.
func selectModel(ctx context.Context, conn *acp.Connection, session, model string) error {
	err := setOption(ctx, conn, session, "model", model)
	if err == nil {
		return nil
	}
	_, fallback := acp.SendRequest[json.RawMessage](conn, ctx, "session/set_model", map[string]string{
		"sessionId": session, "modelId": model,
	})
	if fallback == nil {
		return nil
	}
	return err
}

func setOption(ctx context.Context, conn *acp.Connection, session, option, value string) error {
	_, err := acp.SendRequest[json.RawMessage](conn, ctx, acp.AgentMethodSessionSetConfigOption, map[string]string{
		"sessionId": session, "configId": option, "value": value,
	})
	if err != nil {
		return fmt.Errorf("select harness %s %q: %w", option, value, describe(err))
	}
	return nil
}

// describe keeps the JSON-RPC message and optional details of a harness error.
func describe(err error) error {
	var rpc *acp.RequestError
	if errors.As(err, &rpc) {
		var data struct {
			Details string `json:"details"`
		}
		if len(rpc.Data) > 0 && json.Unmarshal(rpc.Data, &data) == nil && data.Details != "" {
			return fmt.Errorf("JSON-RPC error %d: %s: %s", rpc.Code, rpc.Message, data.Details)
		}
		return fmt.Errorf("JSON-RPC error %d: %s", rpc.Code, rpc.Message)
	}
	return err
}

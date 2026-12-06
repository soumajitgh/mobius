package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"time"

	acp "github.com/coder/acp-go-sdk"
)

const (
	openCodeStartupTimeout = 10 * time.Second
	openCodeShutdownGrace  = 3 * time.Second
)

// Run serves the private API while the sandbox's ACP connection is available.
func Run(ctx context.Context) error {
	state, err := os.MkdirTemp("", "mobius-opencode-")
	if err != nil {
		return fmt.Errorf("create OpenCode state directory: %w", err)
	}
	defer os.RemoveAll(state)

	processCtx, stopProcess := context.WithCancel(ctx)
	defer stopProcess()
	cmd := exec.CommandContext(processCtx, "/usr/local/bin/opencode", "acp")
	cmd.Dir = "/workspace"
	cmd.Env = []string{
		"HOME=" + state,
		"TMPDIR=" + state,
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"BUN_RUNTIME_TRANSPILER_CACHE_PATH=0",
	}
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("open OpenCode stdin: %w", err)
	}
	defer stdin.Close()
	stdout, childOutput, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("open OpenCode stdout: %w", err)
	}
	defer stdout.Close()
	cmd.Stdout = childOutput
	cmd.Cancel = stdin.Close
	cmd.WaitDelay = openCodeShutdownGrace
	startErr := cmd.Start()
	// Only the child keeps the write end so ACP sees EOF if it exits.
	_ = childOutput.Close()
	if startErr != nil {
		return fmt.Errorf("start OpenCode ACP: %w", startErr)
	}

	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	defer func() {
		stopProcess()
		<-exited
	}()

	startup, cancelStartup := context.WithTimeout(ctx, openCodeStartupTimeout)
	connection, err := initializeACP(startup, stdin, stdout)
	cancelStartup()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	log.Printf("OpenCode ACP initialized with protocol version %d", acp.ProtocolVersionNumber)

	listener, err := net.Listen("tcp", ListenAddress)
	if err != nil {
		return fmt.Errorf("listen for runner API: %w", err)
	}
	defer listener.Close()

	apiCtx, stopAPI := context.WithCancel(ctx)
	defer stopAPI()
	go func() {
		select {
		case <-exited:
		case <-connection.Done():
		case <-apiCtx.Done():
		}
		stopAPI()
	}()
	log.Printf("runner API listening on %s", listener.Addr())
	err = serve(apiCtx, listener)
	if err != nil || ctx.Err() != nil {
		return err
	}
	return errors.New("OpenCode ACP disconnected")
}

func initializeACP(ctx context.Context, stdin io.Writer, stdout io.Reader) (*acp.Connection, error) {
	connection := acp.NewConnection(func(_ context.Context, method string, _ json.RawMessage) (any, *acp.RequestError) {
		return nil, acp.NewMethodNotFound(method)
	}, stdin, stdout)
	connection.SetLogger(slog.New(slog.DiscardHandler))

	response, err := acp.SendRequest[acp.InitializeResponse](connection, ctx, acp.AgentMethodInitialize, acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersionNumber,
		ClientInfo:      &acp.Implementation{Name: "mobius-runner", Version: "dev"},
	})
	if err != nil {
		var rpcError *acp.RequestError
		if errors.As(err, &rpcError) {
			return nil, fmt.Errorf("initialize OpenCode ACP: JSON-RPC error %d", rpcError.Code)
		}
		return nil, fmt.Errorf("initialize OpenCode ACP: %w", err)
	}
	if response.ProtocolVersion != acp.ProtocolVersionNumber {
		return nil, fmt.Errorf("initialize OpenCode ACP: unsupported protocol version %d", response.ProtocolVersion)
	}
	return connection, nil
}

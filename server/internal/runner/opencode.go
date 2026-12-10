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
	"strings"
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

	process, err := startACP(ctx, []string{openCodeBinary, "acp"}, "/workspace", []string{
		"HOME=" + state,
		"TMPDIR=" + state,
		"PATH=" + harnessPath,
		"BUN_RUNTIME_TRANSPILER_CACHE_PATH=0",
	}, nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer process.stop()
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
		case <-process.exited:
		case <-process.conn.Done():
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

const harnessPath = "/usr/local/bin:/usr/bin:/bin"

// acpProcess is an ACP server child with an initialized connection.
type acpProcess struct {
	conn *acp.Connection
	// agent names the harness, such as "OpenCode 2.4.5".
	agent  string
	exited <-chan struct{}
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
		return nil, fmt.Errorf("open OpenCode stdin: %w", err)
	}
	stdout, childOutput, err := os.Pipe()
	if err != nil {
		stopProcess()
		_ = stdin.Close()
		return nil, fmt.Errorf("open OpenCode stdout: %w", err)
	}
	cmd.Stdout = childOutput
	cmd.Cancel = stdin.Close
	cmd.WaitDelay = openCodeShutdownGrace
	startErr := cmd.Start()
	// Only the child keeps the write end so ACP sees EOF if it exits.
	_ = childOutput.Close()
	if startErr != nil {
		stopProcess()
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("start OpenCode ACP: %w", startErr)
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

	startup, cancelStartup := context.WithTimeout(ctx, openCodeStartupTimeout)
	p.conn, p.agent, err = initializeACP(startup, stdin, stdout, handler)
	cancelStartup()
	if err != nil {
		p.stop()
		return nil, err
	}
	return p, nil
}

// initializeACP returns the connection and the agent's name and version, such
// as "OpenCode 2.4.5", when the agent reports them.
func initializeACP(ctx context.Context, stdin io.Writer, stdout io.Reader, handler acp.MethodHandler) (*acp.Connection, string, error) {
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
			return nil, "", fmt.Errorf("initialize OpenCode ACP: JSON-RPC error %d", rpcError.Code)
		}
		return nil, "", fmt.Errorf("initialize OpenCode ACP: %w", err)
	}
	if response.ProtocolVersion != acp.ProtocolVersionNumber {
		return nil, "", fmt.Errorf("initialize OpenCode ACP: unsupported protocol version %d", response.ProtocolVersion)
	}
	var agent string
	if info := response.AgentInfo; info != nil {
		agent = strings.TrimSpace(info.Name + " " + info.Version)
	}
	return connection, agent, nil
}

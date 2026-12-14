package runner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"

	acp "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

// Run is the runner's mode without a subcommand. It starts OpenCode's ACP
// server and serves the health endpoint while that connection stays up, so
// Compose can confirm the sandbox image starts a harness.
func Run(ctx context.Context) error {
	state, err := os.MkdirTemp("", "mobius-opencode-")
	if err != nil {
		return fmt.Errorf("create OpenCode state directory: %w", err)
	}
	defer os.RemoveAll(state)

	argv, env := openCodeProbe(state)
	process, err := startACP(ctx, argv, protocol.WorkspaceRoot, env, nil)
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

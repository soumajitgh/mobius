package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/harness"
)

const (
	ListenAddress = ":8081"
	LocalURL      = "http://127.0.0.1" + ListenAddress
	healthPath    = "/health"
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

	argv, env := harness.OpenCodeProbe(state)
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

type healthResponse struct {
	Status string `json:"status"`
}

func serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{
		Handler:           handler(),
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}

	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	shutdownErr := server.Shutdown(shutdown)
	if shutdownErr != nil {
		_ = server.Close()
	}
	serveErr := <-done
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(shutdownErr, serveErr)
}

func handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+healthPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(healthResponse{Status: "ok"})
	})
	return mux
}

var healthClient = &http.Client{
	Transport: &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func CheckHealth(ctx context.Context, baseURL string) error {
	endpoint, err := url.Parse(baseURL)
	if err != nil || endpoint.Scheme != "http" || endpoint.Hostname() == "" || endpoint.User != nil ||
		(endpoint.Path != "" && endpoint.Path != "/") || endpoint.ForceQuery || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return fmt.Errorf("runner URL must be an HTTP origin")
	}
	endpoint.Path = healthPath
	endpoint.RawPath = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return err
	}
	resp, err := healthClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("runner health returned HTTP %d", resp.StatusCode)
	}
	var health healthResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&health); err != nil {
		return fmt.Errorf("decode runner health: %w", err)
	}
	if health.Status != "ok" {
		return fmt.Errorf("runner health did not report ok")
	}
	return nil
}

package editor

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/yamux"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

func TestRunTunnelsHTTPThroughYamux(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Got-Path", r.URL.Path)
		w.Header().Set("X-Got-Query", r.URL.RawQuery)
		_, _ = w.Write([]byte("hello-from-openvscode"))
	}))
	defer backend.Close()
	backendAddr := strings.TrimPrefix(backend.URL, "http://")

	serverInR, serverInW := io.Pipe()
	serverOutR, serverOutW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var gotReq protocol.EditorRequest
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, serverInR, serverOutW, Options{
			StartServer: func(ctx context.Context, req protocol.EditorRequest) (string, <-chan error, func(), error) {
				gotReq = req
				exited := make(chan error)
				return backendAddr, exited, func() {}, nil
			},
		})
	}()

	reqBytes, err := json.Marshal(protocol.EditorRequest{
		BasePath: "/web/editor/sess-1",
		Token:    "secret-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := serverInW.Write(append(reqBytes, '\n')); err != nil {
		t.Fatal(err)
	}

	outBuf := bufio.NewReader(serverOutR)
	line, err := outBuf.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read ready line: %v", err)
	}
	var ready protocol.EditorReady
	if err := json.Unmarshal(line, &ready); err != nil {
		t.Fatalf("unmarshal ready: %v", err)
	}
	if !ready.Ready || ready.Error != "" {
		t.Fatalf("unexpected ready response: %+v", ready)
	}
	if gotReq.BasePath != "/web/editor/sess-1" || gotReq.Token != "secret-token" {
		t.Fatalf("unexpected request forwarded to StartServer: %+v", gotReq)
	}

	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	mux, err := yamux.Client(&streamRWC{
		r: outBuf,
		w: serverInW,
		closeFn: func() error {
			_ = serverInW.Close()
			_ = serverOutR.Close()
			return nil
		},
	}, cfg)
	if err != nil {
		t.Fatalf("yamux client: %v", err)
	}
	defer mux.Close()

	httpClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return mux.Open()
			},
		},
	}

	resp, err := httpClient.Get("http://editor.local/web/editor/sess-1/?folder=/workspace")
	if err != nil {
		t.Fatalf("GET over tunnel: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "hello-from-openvscode" {
		t.Fatalf("unexpected response: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Got-Path") != "/web/editor/sess-1/" || resp.Header.Get("X-Got-Query") != "folder=/workspace" {
		t.Fatalf("unexpected forwarded path/query: %q %q", resp.Header.Get("X-Got-Path"), resp.Header.Get("X-Got-Query"))
	}

	_ = mux.Close()
	_ = serverInW.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

func TestSeedDefaultSettings(t *testing.T) {
	dir := t.TempDir()
	machineDir := filepath.Join(dir, "Machine")
	userDir := filepath.Join(dir, "User")

	if err := seedDefaultSettings(machineDir, userDir); err != nil {
		t.Fatalf("seedDefaultSettings: %v", err)
	}
	for _, d := range []string{machineDir, userDir} {
		data, err := os.ReadFile(filepath.Join(d, "settings.json"))
		if err != nil {
			t.Fatalf("read seeded settings in %s: %v", d, err)
		}
		if !strings.Contains(string(data), `"workbench.colorTheme": "Default Dark Modern"`) {
			t.Fatalf("unexpected settings in %s: %q", d, data)
		}
	}

	// Existing user customization must not be overwritten.
	custom := `{"workbench.colorTheme": "Default Light Modern"}`
	if err := os.WriteFile(filepath.Join(userDir, "settings.json"), []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := seedDefaultSettings(machineDir, userDir); err != nil {
		t.Fatalf("second seedDefaultSettings: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(userDir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != custom {
		t.Fatalf("user settings overwritten: got %q, want %q", data, custom)
	}
}

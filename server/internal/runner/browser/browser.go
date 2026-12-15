// Package browser runs a session's web browser and lets the harness and the
// live view share it.
//
// The session host owns one headless Chromium per session (Supervisor). It
// starts the browser the first time the harness's browser tools need it, and
// stops it when the host exits. The harness reaches it through an MCP server
// (RunMCP): Playwright MCP, attached to the browser over the Chrome DevTools
// Protocol (CDP). The live view (RunView) attaches to the same browser and
// streams what it draws.
//
// The DevTools endpoint listens on loopback inside the session container
// only. Chromium runs without its own sandbox, which cannot start in a
// container with every capability dropped: the container is the boundary.
package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Paths of the browser in the sandbox image.
const (
	// Executable is Chromium's headless shell.
	Executable = "/opt/mobius/browser/chromium"
	// nodePath and mcpEntry run Playwright MCP.
	nodePath = "/opt/mobius/node/bin/node"
	mcpEntry = "/opt/mobius/browser/mcp/node_modules/@playwright/mcp/cli.js"
)

// The browser's window, which is also the size of its pages.
const (
	WindowWidth  = 1280
	WindowHeight = 720
)

// ErrNotRunning reports a session whose browser is not running.
var ErrNotRunning = errors.New("the session's browser is not running")

// Available reports whether the sandbox image ships the browser.
func Available() bool {
	for _, p := range []string{Executable, nodePath, mcpEntry} {
		if _, err := os.Stat(p); err != nil {
			return false
		}
	}
	return true
}

// Dir is a session's browser state directory.
type Dir string

func (d Dir) profile() string { return filepath.Join(string(d), "profile") }
func (d Dir) output() string  { return filepath.Join(string(d), "output") }
func (d Dir) socket() string  { return filepath.Join(string(d), "control.sock") }
func (d Dir) log() string     { return filepath.Join(string(d), "chromium.log") }

// endpointTimeout bounds one probe of the DevTools endpoint.
const endpointTimeout = 2 * time.Second

// Endpoint returns the running browser's DevTools HTTP origin, such as
// http://127.0.0.1:40031, and its browser WebSocket URL. It returns
// ErrNotRunning when no browser answers.
func Endpoint(ctx context.Context, dir Dir) (origin, socketURL string, err error) {
	port, err := activePort(dir)
	if err != nil {
		return "", "", ErrNotRunning
	}
	origin = "http://127.0.0.1:" + strconv.Itoa(port)
	ctx, cancel := context.WithTimeout(ctx, endpointTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/json/version", nil)
	if err != nil {
		return "", "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", ErrNotRunning
	}
	defer resp.Body.Close()
	var version struct {
		Socket string `json:"webSocketDebuggerUrl"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 64<<10)).Decode(&version) != nil ||
		!strings.HasPrefix(version.Socket, "ws://127.0.0.1:") {
		return "", "", ErrNotRunning
	}
	return origin, version.Socket, nil
}

// activePort reads the port Chromium chose, from the DevToolsActivePort file
// it writes into its profile.
func activePort(dir Dir) (int, error) {
	f, err := os.Open(filepath.Join(dir.profile(), "DevToolsActivePort"))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadString('\n')
	if err != nil && line == "" {
		return 0, err
	}
	port, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid DevTools port %q", strings.TrimSpace(line))
	}
	return port, nil
}

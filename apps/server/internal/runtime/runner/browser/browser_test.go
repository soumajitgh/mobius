package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

func TestPrepareDir(t *testing.T) {
	root := t.TempDir()
	dir := Dir(filepath.Join(root, "browser"))
	if err := prepareDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := prepareDir(dir); err != nil {
		t.Fatalf("reuse after restart: %v", err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(string(dir), link); err != nil {
		t.Fatal(err)
	}
	if err := prepareDir(Dir(link)); err == nil {
		t.Fatal("accepted a symlink")
	}
	if err := os.Chmod(string(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := prepareDir(dir); err == nil {
		t.Fatal("accepted a shared directory")
	}
}

func TestNormalizeConfig(t *testing.T) {
	for _, tc := range []struct{ in, want protocol.BrowserViewConfig }{
		{protocol.BrowserViewConfig{}, protocol.BrowserViewConfig{MaxWidth: WindowWidth, MaxHeight: WindowHeight, Quality: defaultQuality}},
		{protocol.BrowserViewConfig{MaxWidth: 320, MaxHeight: 180, Quality: 60}, protocol.BrowserViewConfig{MaxWidth: 320, MaxHeight: 180, Quality: 60}},
		{protocol.BrowserViewConfig{MaxWidth: 1, MaxHeight: 99999, Quality: 500}, protocol.BrowserViewConfig{MaxWidth: minViewSize, MaxHeight: WindowHeight, Quality: 100}},
		{protocol.BrowserViewConfig{MaxWidth: -5, Quality: -1}, protocol.BrowserViewConfig{MaxWidth: minViewSize, MaxHeight: WindowHeight, Quality: 1}},
	} {
		if got := normalizeConfig(tc.in); got != tc.want {
			t.Errorf("normalizeConfig(%+v) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

func TestReadConfigsKeepsTheLatest(t *testing.T) {
	var in bytes.Buffer
	for _, w := range []int{100, 200, 300} {
		raw, _ := json.Marshal(protocol.BrowserViewConfig{MaxWidth: w})
		if err := protocol.WriteBrowserFrame(&in, protocol.BrowserConfig, raw); err != nil {
			t.Fatal(err)
		}
	}
	// Frames of other kinds and bad configs are skipped.
	_ = protocol.WriteBrowserFrame(&in, protocol.BrowserStateFrame, []byte("{}"))
	_ = protocol.WriteBrowserFrame(&in, protocol.BrowserConfig, []byte("not json"))
	out := make(chan protocol.BrowserViewConfig, 1)
	readConfigs(&in, out)
	if got := <-out; got.MaxWidth != 300 {
		t.Fatalf("config = %+v, want the last one", got)
	}
}

func writePort(t *testing.T, dir Dir, port string) {
	t.Helper()
	if err := os.MkdirAll(dir.profile(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir.profile(), "DevToolsActivePort"), []byte(port+"\n/devtools/browser/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEndpoint(t *testing.T) {
	dir := Dir(t.TempDir())
	if _, _, err := Endpoint(t.Context(), dir); err != ErrNotRunning {
		t.Fatalf("endpoint without a browser = %v, want ErrNotRunning", err)
	}
	socket := "ws://127.0.0.1:1/devtools/browser/x"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/version" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"webSocketDebuggerUrl":%q}`, socket)
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	writePort(t, dir, port)
	origin, got, err := Endpoint(t.Context(), dir)
	if err != nil || origin != "http://127.0.0.1:"+port || got != socket {
		t.Fatalf("endpoint = %q, %q, %v", origin, got, err)
	}
	// A DevTools socket off loopback is refused.
	socket = "ws://203.0.113.9:9222/devtools/browser/x"
	if _, _, err := Endpoint(t.Context(), dir); err != ErrNotRunning {
		t.Fatalf("endpoint with a remote socket = %v, want ErrNotRunning", err)
	}
	writePort(t, dir, "not-a-port")
	if _, _, err := Endpoint(t.Context(), dir); err != ErrNotRunning {
		t.Fatalf("endpoint with a bad port file = %v, want ErrNotRunning", err)
	}
}

func tinyJPEG(t *testing.T, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestViewFollowRetriesAfterStartScreencastFailureAndIgnoresDuplicateDiscovery(t *testing.T) {
	imgData := tinyJPEG(t, 320, 180)
	var (
		mu              sync.Mutex
		attachedTargets []string
		screencastTries int
		capturedClip    map[string]float64
	)
	readyToEmit := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ctx := r.Context()
		var writeMu sync.Mutex
		send := func(msg any) {
			writeMu.Lock()
			defer writeMu.Unlock()
			_ = wsjson.Write(ctx, ws, msg)
		}
		go func() {
			<-readyToEmit
			// Trigger a targetInfoChanged event on t2 so the view retries following it.
			send(map[string]any{
				"method": "Target.targetInfoChanged",
				"params": map[string]any{
					"targetInfo": targetInfo{TargetID: "t2", Type: "page", URL: "https://example.com/loaded", Title: "Loaded"},
				},
			})
		}()
		for {
			var msg cdpMessage
			if err := wsjson.Read(ctx, ws, &msg); err != nil {
				return
			}
			switch msg.Method {
			case "Target.getTargets":
				send(map[string]any{
					"id": msg.ID,
					"result": map[string]any{
						"targetInfos": []targetInfo{
							{TargetID: "t1", Type: "page", URL: "https://first.test/", Title: "First"},
							{TargetID: "t2", Type: "page", URL: "https://example.com/", Title: "Second"},
						},
					},
				})
			case "Target.setDiscoverTargets":
				// Replay targetCreated in reverse order, as Chromium does for existing targets.
				send(map[string]any{
					"method": "Target.targetCreated",
					"params": map[string]any{"targetInfo": targetInfo{TargetID: "t2", Type: "page", URL: "https://example.com/", Title: "Second"}},
				})
				send(map[string]any{
					"method": "Target.targetCreated",
					"params": map[string]any{"targetInfo": targetInfo{TargetID: "t1", Type: "page", URL: "https://first.test/", Title: "First"}},
				})
				send(map[string]any{"id": msg.ID, "result": map[string]any{}})
			case "Target.attachToTarget":
				var p struct {
					TargetID string `json:"targetId"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				mu.Lock()
				attachedTargets = append(attachedTargets, p.TargetID)
				sid := fmt.Sprintf("s-%d", len(attachedTargets))
				mu.Unlock()
				send(map[string]any{"id": msg.ID, "result": map[string]any{"sessionId": sid}})
			case "Target.detachFromTarget":
				send(map[string]any{"id": msg.ID, "result": map[string]any{}})
			case "Page.startScreencast":
				mu.Lock()
				screencastTries++
				try := screencastTries
				mu.Unlock()
				if try == 1 {
					send(map[string]any{"id": msg.ID, "error": map[string]any{"code": -32000, "message": "not ready"}})
					close(readyToEmit)
					continue
				}
				send(map[string]any{"id": msg.ID, "result": map[string]any{}})
			case "Page.getLayoutMetrics":
				// Report a resized viewport (800x600) instead of the default 1280x720.
				send(map[string]any{
					"id": msg.ID,
					"result": map[string]any{
						"cssLayoutViewport": map[string]any{"clientWidth": 800, "clientHeight": 600},
					},
				})
			case "Page.captureScreenshot":
				var p struct {
					Clip map[string]float64 `json:"clip"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				mu.Lock()
				capturedClip = p.Clip
				mu.Unlock()
				send(map[string]any{"id": msg.ID, "result": map[string]any{"data": imgData}})
			}
		}
	}))
	defer srv.Close()

	outR, outW := io.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	v := &view{
		out:     &frameWriter{w: outW},
		configs: make(chan protocol.BrowserViewConfig, 1),
		cfg:     protocol.BrowserViewConfig{MaxWidth: 320, MaxHeight: 180, Quality: 60},
	}
	done := make(chan error, 1)
	go func() {
		done <- v.watch(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"))
		_ = outW.Close()
	}()

	// Wait until the view recovers from the initial startScreencast failure and
	// emits a frame for t2.
	var gotFrame protocol.BrowserFrameHeader
	for {
		kind, payload, err := protocol.ReadBrowserFrame(outR)
		if err != nil {
			t.Fatalf("read frame before image: %v", err)
		}
		if kind == protocol.BrowserFrame {
			gotFrame, _, err = protocol.ParseImage(payload)
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	cancel()
	_, _ = io.Copy(io.Discard, outR)
	<-done

	if gotFrame.Tab != "t2" {
		t.Fatalf("frame tab = %q, want t2", gotFrame.Tab)
	}
	mu.Lock()
	defer mu.Unlock()
	if screencastTries < 2 {
		t.Fatalf("screencastTries = %d, want retry after initial failure", screencastTries)
	}
	for _, target := range attachedTargets {
		if target != "t2" {
			t.Fatalf("attachedTargets = %v, duplicate targetCreated unexpectedly switched to %q", attachedTargets, target)
		}
	}
	if capturedClip["width"] != 800 || capturedClip["height"] != 600 {
		t.Fatalf("captureScreenshot clip = %v, want 800x600 from layout metrics", capturedClip)
	}
}

// TestBrowserInSandbox drives the real browser. It runs inside the sandbox
// image, where Chromium is installed: run make test-browser.
func TestBrowserInSandbox(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_BROWSER") != "1" {
		t.Skip("run inside the sandbox image with MOBIUS_TEST_BROWSER=1")
	}
	dir := Dir(protocol.BrowserDir)
	changes := make(chan bool, 8)
	sup, err := Start(dir, func(running bool) { changes <- running })
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()

	// The view waits while no browser runs.
	viewIn, viewInW := io.Pipe()
	viewOutR, viewOut := io.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	viewDone := make(chan error, 1)
	go func() { viewDone <- RunView(ctx, viewIn, viewOut, dir) }()
	next := func(want byte) []byte {
		t.Helper()
		for {
			kind, payload, err := protocol.ReadBrowserFrame(viewOutR)
			if err != nil {
				t.Fatalf("read view frame: %v", err)
			}
			if kind == want {
				return payload
			}
		}
	}
	var st protocol.BrowserState
	if err := json.Unmarshal(next(protocol.BrowserStateFrame), &st); err != nil || st.Running {
		t.Fatalf("first state = %+v, %v, want not running", st, err)
	}

	// The browser tools' control socket starts the browser.
	origin, err := ensure(ctx, dir)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if !strings.HasPrefix(origin, "http://127.0.0.1:") {
		t.Fatalf("origin = %q", origin)
	}
	if running := <-changes; !running {
		t.Fatal("the supervisor reported a stop, want a start")
	}
	again, err := ensure(ctx, dir)
	if err != nil || again != origin {
		t.Fatalf("second ensure = %q, %v, want the same browser", again, err)
	}

	// Once it runs, the view reports its tab and a picture of it.
	for {
		if err := json.Unmarshal(next(protocol.BrowserStateFrame), &st); err != nil {
			t.Fatal(err)
		}
		if st.Running && st.Active != "" {
			break
		}
	}
	head, img, err := protocol.ParseImage(next(protocol.BrowserFrame))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(img))
	if err != nil || cfg.Width != head.Width || head.Width > WindowWidth || head.Tab != st.Active {
		t.Fatalf("frame %+v decodes to %+v, %v", head, cfg, err)
	}

	// A smaller config shrinks the pictures.
	raw, _ := json.Marshal(protocol.BrowserViewConfig{MaxWidth: 320, MaxHeight: 180, Quality: 50})
	if err := protocol.WriteBrowserFrame(viewInW, protocol.BrowserConfig, raw); err != nil {
		t.Fatal(err)
	}
	for {
		head, _, err = protocol.ParseImage(next(protocol.BrowserFrame))
		if err != nil {
			t.Fatal(err)
		}
		if head.Width <= 320 {
			break
		}
	}

	// The view follows a tab the harness opens.
	_, socketURL, err := Endpoint(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := dialCDP(ctx, socketURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.close()
	var created struct {
		TargetID string `json:"targetId"`
	}
	page := "data:text/html,<title>Mobius</title><h1 style='font-size:120px'>Hello</h1>"
	if err := conn.call(ctx, "", "Target.createTarget", map[string]any{"url": page}, &created); err != nil {
		t.Fatal(err)
	}
	for {
		if err := json.Unmarshal(next(protocol.BrowserStateFrame), &st); err != nil {
			t.Fatal(err)
		}
		if st.Active == created.TargetID && len(st.Tabs) == 2 {
			break
		}
	}
	for {
		head, _, err = protocol.ParseImage(next(protocol.BrowserFrame))
		if err != nil {
			t.Fatal(err)
		}
		if head.Tab == created.TargetID {
			break
		}
	}

	// Closing the view's input ends it.
	_ = viewInW.Close()
	go func() { _, _ = io.Copy(io.Discard, viewOutR) }()
	select {
	case err := <-viewDone:
		if err != nil {
			t.Fatalf("view ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the view did not end when its input closed")
	}

	// A browser that exits by itself is reported; Close stops it silently.
	conn.close()
	sup.mu.Lock()
	pid := sup.cmd.Process.Pid
	sup.mu.Unlock()
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
	select {
	case running := <-changes:
		if running {
			t.Fatal("got a start, want the stop")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the supervisor did not report the browser's exit")
	}
	if _, err := ensure(ctx, dir); err != nil {
		t.Fatalf("restart: %v", err)
	}
	<-changes
	sup.Close()
	if _, _, err := Endpoint(ctx, dir); err != ErrNotRunning {
		t.Fatalf("endpoint after Close = %v, want ErrNotRunning", err)
	}
	select {
	case running := <-changes:
		t.Fatalf("Close reported running=%v", running)
	default:
	}
}

// TestMCPInSandbox runs the runner's browser-mcp command the way a harness
// does. It runs inside the sandbox image, with a writable session state
// directory.
func TestMCPInSandbox(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_BROWSER") != "1" {
		t.Skip("run inside the sandbox image with MOBIUS_TEST_BROWSER=1")
	}
	dir := Dir(protocol.BrowserDir)
	changes := make(chan bool, 8)
	sup, err := Start(dir, func(running bool) { changes <- running })
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/mobius-runner", protocol.BrowserMCPCommand)
	cmd.Dir = t.TempDir()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	replies := json.NewDecoder(stdout)
	call := func(id int, method string, params any) json.RawMessage {
		t.Helper()
		line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := stdin.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
		for {
			var msg struct {
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if err := replies.Decode(&msg); err != nil {
				t.Fatalf("read %s reply: %v", method, err)
			}
			if msg.ID == id {
				if msg.Error != nil {
					t.Fatalf("%s failed: %s", method, msg.Error)
				}
				return msg.Result
			}
		}
	}
	call(1, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "0"}})
	_, _ = stdin.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"))
	tools := call(2, "tools/list", map[string]any{})
	for _, name := range []string{"browser_navigate", "browser_snapshot"} {
		if !bytes.Contains(tools, []byte(`"name":"`+name+`"`)) {
			t.Fatalf("missing MCP tool %s", name)
		}
	}
	// Listing the tools does not start the browser.
	if _, _, err := Endpoint(ctx, dir); err != ErrNotRunning {
		t.Fatalf("the browser runs before any tool used it: %v", err)
	}

	result := call(3, "tools/call", map[string]any{"name": "browser_navigate", "arguments": map[string]any{"url": "data:text/html,<title>Lazy start</title>hi"}})
	if !strings.Contains(string(result), "Lazy start") || strings.Contains(string(result), `"isError":true`) {
		t.Fatalf("navigate result = %s", result)
	}
	select {
	case running := <-changes:
		if !running {
			t.Fatal("got a stop, want a start")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the supervisor did not report the browser starting")
	}
	result = call(4, "tools/call", map[string]any{"name": "browser_snapshot", "arguments": map[string]any{}})
	if !strings.Contains(string(result), "Lazy start") || strings.Contains(string(result), `"isError":true`) {
		t.Fatalf("snapshot result = %s", result)
	}
	// Snapshots stay in session state, out of the working directory.
	if entries, _ := os.ReadDir(cmd.Dir); len(entries) != 0 {
		t.Fatalf("the browser tools wrote into the working directory: %v", entries)
	}

	// After the browser crashes, the next tool call starts a new one.
	sup.mu.Lock()
	pid := sup.cmd.Process.Pid
	sup.mu.Unlock()
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
	select {
	case running := <-changes:
		if running {
			t.Fatal("got a start, want the crash")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the supervisor did not report the crash")
	}
	// Playwright MCP needs a moment to notice the lost connection: a call
	// made right after the crash fails, and the one after it recovers.
	time.Sleep(time.Second)
	result = call(5, "tools/call", map[string]any{"name": "browser_navigate", "arguments": map[string]any{"url": "data:text/html,<title>After crash</title>hi"}})
	if !strings.Contains(string(result), "After crash") || strings.Contains(string(result), `"isError":true`) {
		t.Fatalf("navigate after a crash = %s", result)
	}

	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("browser-mcp exit: %v", err)
	}
}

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

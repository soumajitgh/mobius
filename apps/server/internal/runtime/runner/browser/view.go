package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/jpeg"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

const (
	// pollInterval is how often the view looks for a browser while none runs.
	pollInterval = time.Second
	// defaultQuality is the JPEG quality of frames before a config sets one.
	defaultQuality = 70
	// minViewSize is the smallest frame size a config may ask for.
	minViewSize = 64
	// viewCallTimeout bounds one DevTools command of the view.
	viewCallTimeout = 10 * time.Second
)

// RunView streams the session's browser to w until ctx ends or r closes. It
// reads config frames from r and writes state and frame frames to w: a state
// frame whenever the browser starts or stops or its tabs change, and a frame
// each time the followed tab repaints. It follows the tab the harness most
// recently opened or navigated.
func RunView(ctx context.Context, r io.Reader, w io.Writer, dir Dir) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	v := &view{
		out:     &frameWriter{w: w},
		configs: make(chan protocol.BrowserViewConfig, 1),
		cfg:     protocol.BrowserViewConfig{MaxWidth: WindowWidth, MaxHeight: WindowHeight, Quality: defaultQuality},
	}
	go func() {
		readConfigs(r, v.configs)
		cancel()
	}()
	if err := v.sendState(protocol.BrowserState{}); err != nil {
		return err
	}
	for ctx.Err() == nil {
		_, socketURL, err := Endpoint(ctx, dir)
		if err == nil {
			err = v.watch(ctx, socketURL)
			if ctx.Err() != nil {
				return nil
			}
			if err := v.sendState(protocol.BrowserState{}); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
		case cfg := <-v.configs:
			v.cfg = cfg
		case <-time.After(pollInterval):
		}
	}
	return nil
}

// readConfigs passes each valid config frame on, keeping only the latest one
// waiting, until r ends.
func readConfigs(r io.Reader, out chan protocol.BrowserViewConfig) {
	for {
		kind, payload, err := protocol.ReadBrowserFrame(r)
		if err != nil {
			return
		}
		if kind != protocol.BrowserConfig {
			continue
		}
		var cfg protocol.BrowserViewConfig
		if json.Unmarshal(payload, &cfg) != nil {
			continue
		}
		cfg = normalizeConfig(cfg)
		select {
		case <-out:
		default:
		}
		out <- cfg
	}
}

// normalizeConfig fills defaults and keeps sizes and quality in range.
func normalizeConfig(cfg protocol.BrowserViewConfig) protocol.BrowserViewConfig {
	clamp := func(v, lo, hi, def int) int {
		if v == 0 {
			return def
		}
		return max(lo, min(hi, v))
	}
	cfg.MaxWidth = clamp(cfg.MaxWidth, minViewSize, WindowWidth, WindowWidth)
	cfg.MaxHeight = clamp(cfg.MaxHeight, minViewSize, WindowHeight, WindowHeight)
	cfg.Quality = clamp(cfg.Quality, 1, 100, defaultQuality)
	return cfg
}

// frameWriter serializes frames to the runner's stdout.
type frameWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (f *frameWriter) write(kind byte, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return protocol.WriteBrowserFrame(f.w, kind, payload)
}

type view struct {
	out       *frameWriter
	configs   chan protocol.BrowserViewConfig
	cfg       protocol.BrowserViewConfig
	lastState []byte
}

func (v *view) sendState(state protocol.BrowserState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if bytes.Equal(raw, v.lastState) {
		return nil
	}
	v.lastState = raw
	return v.out.write(protocol.BrowserStateFrame, raw)
}

// tab is a page target the view knows.
type tab struct {
	protocol.BrowserTab
	// activity orders tabs by when the harness last opened or navigated
	// them.
	activity int
}

type targetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	URL      string `json:"url"`
	Title    string `json:"title"`
}

// watch follows one running browser until it closes or ctx ends.
func (v *view) watch(ctx context.Context, socketURL string) error {
	conn, err := dialCDP(ctx, socketURL)
	if err != nil {
		return err
	}
	defer conn.close()
	call := func(session, method string, params, result any) error {
		cctx, cancel := context.WithTimeout(ctx, viewCallTimeout)
		defer cancel()
		return conn.call(cctx, session, method, params, result)
	}

	tabs := map[string]*tab{}
	activity := 0
	var active, session string

	note := func(info targetInfo, created bool) bool {
		if info.Type != "page" || strings.HasPrefix(info.URL, "devtools://") {
			return false
		}
		t, ok := tabs[info.TargetID]
		if !ok {
			t = &tab{}
			tabs[info.TargetID] = t
		}
		navigated := ok && t.URL != info.URL
		t.BrowserTab = protocol.BrowserTab{ID: info.TargetID, URL: info.URL, Title: info.Title}
		// Target.setDiscoverTargets replays targetCreated for targets
		// Target.getTargets already returned; only genuinely new tabs or
		// navigations count as activity.
		if (!ok && created) || navigated {
			activity++
			t.activity = activity
		}
		return true
	}
	newest := func() string {
		best := ""
		for id, t := range tabs {
			if best == "" || t.activity > tabs[best].activity {
				best = id
			}
		}
		return best
	}
	state := func() protocol.BrowserState {
		list := make([]protocol.BrowserTab, 0, len(tabs))
		for _, t := range tabs {
			list = append(list, t.BrowserTab)
		}
		slices.SortFunc(list, func(a, b protocol.BrowserTab) int {
			return tabs[a.ID].activity - tabs[b.ID].activity
		})
		return protocol.BrowserState{Running: true, Tabs: list, Active: active}
	}
	startScreencast := func() error {
		return call(session, "Page.startScreencast", map[string]any{
			"format": "jpeg", "quality": v.cfg.Quality,
			"maxWidth": v.cfg.MaxWidth, "maxHeight": v.cfg.MaxHeight,
		}, nil)
	}
	follow := func(id string) error {
		if id == active && session != "" {
			return nil
		}
		if session != "" {
			_ = conn.notify(ctx, "", "Target.detachFromTarget", map[string]string{"sessionId": session})
			session = ""
		}
		active = id
		if id == "" {
			return nil
		}
		var attached struct {
			SessionID string `json:"sessionId"`
		}
		if err := call("", "Target.attachToTarget", map[string]any{"targetId": id, "flatten": true}, &attached); err != nil {
			// The tab closed meanwhile; its destroyed event follows.
			return nil
		}
		session = attached.SessionID
		if err := startScreencast(); err != nil {
			// Detach and clear session so a later target event retries instead
			// of treating this tab as already streaming.
			_ = conn.notify(ctx, "", "Target.detachFromTarget", map[string]string{"sessionId": session})
			session = ""
			return nil
		}
		return v.firstFrame(ctx, conn, session, id)
	}

	var targets struct {
		TargetInfos []targetInfo `json:"targetInfos"`
	}
	if err := call("", "Target.getTargets", map[string]any{}, &targets); err != nil {
		return err
	}
	for _, info := range targets.TargetInfos {
		note(info, true)
	}
	if err := call("", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		return err
	}
	if err := follow(newest()); err != nil {
		return err
	}
	if err := v.sendState(state()); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-conn.done():
			return conn.closedErr()
		case cfg := <-v.configs:
			v.cfg = cfg
			if session != "" {
				_ = call(session, "Page.stopScreencast", map[string]any{}, nil)
				_ = startScreencast()
				_ = v.firstFrame(ctx, conn, session, active)
			}
		case ev, ok := <-conn.events:
			if !ok {
				return conn.closedErr()
			}
			switch ev.Method {
			case "Target.targetCreated", "Target.targetInfoChanged":
				var p struct {
					TargetInfo targetInfo `json:"targetInfo"`
				}
				if json.Unmarshal(ev.Params, &p) != nil || !note(p.TargetInfo, ev.Method == "Target.targetCreated") {
					continue
				}
				if err := follow(newest()); err != nil {
					return err
				}
			case "Target.targetDestroyed":
				var p struct {
					TargetID string `json:"targetId"`
				}
				if json.Unmarshal(ev.Params, &p) != nil || tabs[p.TargetID] == nil {
					continue
				}
				delete(tabs, p.TargetID)
				if p.TargetID == active {
					session = ""
					if err := follow(newest()); err != nil {
						return err
					}
				}
			case "Target.detachedFromTarget":
				var p struct {
					SessionID string `json:"sessionId"`
				}
				if json.Unmarshal(ev.Params, &p) == nil && p.SessionID == session && session != "" {
					session = ""
					if err := follow(active); err != nil {
						return err
					}
				}
				continue
			case "Page.screencastFrame":
				if ev.Session != session || session == "" {
					continue
				}
				var p struct {
					Data      string `json:"data"`
					SessionID int    `json:"sessionId"`
					Metadata  struct {
						Timestamp float64 `json:"timestamp"`
					} `json:"metadata"`
				}
				if json.Unmarshal(ev.Params, &p) != nil {
					continue
				}
				// Acknowledge first: Chromium sends the next frame only then,
				// and writing blocks while the server is slow, which slows
				// the stream instead of queueing frames.
				_ = conn.notify(ctx, session, "Page.screencastFrameAck", map[string]int{"sessionId": p.SessionID})
				ts := time.Now()
				if p.Metadata.Timestamp > 0 {
					sec, frac := math.Modf(p.Metadata.Timestamp)
					ts = time.Unix(int64(sec), int64(frac*1e9))
				}
				if err := v.sendImage(active, p.Data, ts); err != nil {
					return err
				}
			default:
				continue
			}
			if err := v.sendState(state()); err != nil {
				return err
			}
		}
	}
}

// firstFrame sends a screenshot of a tab the view starts following: a still
// page draws nothing, so the screencast alone may never send a frame.
func (v *view) firstFrame(ctx context.Context, conn *cdpConn, session, tabID string) error {
	cctx, cancel := context.WithTimeout(ctx, viewCallTimeout)
	defer cancel()
	var shot struct {
		Data string `json:"data"`
	}
	var metrics struct {
		CSSLayoutViewport struct {
			ClientWidth  float64 `json:"clientWidth"`
			ClientHeight float64 `json:"clientHeight"`
		} `json:"cssLayoutViewport"`
	}
	viewW, viewH := float64(WindowWidth), float64(WindowHeight)
	if err := conn.call(cctx, session, "Page.getLayoutMetrics", map[string]any{}, &metrics); err == nil &&
		metrics.CSSLayoutViewport.ClientWidth > 0 && metrics.CSSLayoutViewport.ClientHeight > 0 {
		viewW = metrics.CSSLayoutViewport.ClientWidth
		viewH = metrics.CSSLayoutViewport.ClientHeight
	}
	params := map[string]any{"format": "jpeg", "quality": v.cfg.Quality, "optimizeForSpeed": true}
	if scale := min(float64(v.cfg.MaxWidth)/viewW, float64(v.cfg.MaxHeight)/viewH); scale < 1 {
		params["clip"] = map[string]any{"x": 0, "y": 0, "width": viewW, "height": viewH, "scale": scale}
	}
	if err := conn.call(cctx, session, "Page.captureScreenshot", params, &shot); err != nil {
		return nil
	}
	return v.sendImage(tabID, shot.Data, time.Now())
}

// sendImage writes one frame from a base64 JPEG.
func (v *view) sendImage(tabID, data string, ts time.Time) error {
	img, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(img))
	if err != nil {
		return nil
	}
	payload, err := protocol.ImagePayload(protocol.BrowserFrameHeader{
		Tab: tabID, Width: cfg.Width, Height: cfg.Height, Time: ts.UnixMilli(),
	}, img)
	if err != nil || len(payload) > protocol.MaxBrowserFrame {
		return nil
	}
	return v.out.write(protocol.BrowserFrame, payload)
}

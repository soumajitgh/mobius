package protocol

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

// Browser subcommands.
const (
	// BrowserMCPCommand is the MCP server the session host gives the
	// harness: it makes sure the session's browser runs, then serves browser
	// tools over stdio.
	BrowserMCPCommand = "browser-mcp"
	// BrowserViewCommand streams the session's browser as JPEG frames. The
	// server writes config frames to the runner's stdin; the runner writes
	// frame, state and error frames to its stdout. It waits while no browser
	// runs and ends when stdin closes.
	BrowserViewCommand = "browser-view"
)

// BrowserDir holds the browser's profile, the browser tools' output and the
// session host's control socket. It is on the container's own filesystem,
// in the sandbox user's home: the session state directory is a bind mount,
// and Docker Desktop's file sharing cannot hold Unix sockets.
const BrowserDir = "/home/mobius/.cache/mobius-browser"

// Browser view frame kinds. A frame has the terminal's layout: its kind, the
// payload's length as a big-endian uint32, then the payload.
const (
	// BrowserFrame carries one screen image: a big-endian uint32 header
	// length, a JSON BrowserFrameHeader, then the JPEG bytes.
	BrowserFrame byte = 'f'
	// BrowserStateFrame carries a JSON BrowserState.
	BrowserStateFrame byte = 's'
	// BrowserConfig carries a JSON BrowserViewConfig.
	BrowserConfig byte = 'c'
)

// MaxBrowserFrame bounds one browser view frame's payload.
const MaxBrowserFrame = 4 << 20

// BrowserFrameHeader describes one screen image.
type BrowserFrameHeader struct {
	// Tab is the ID of the tab the image shows.
	Tab string `json:"tab"`
	// Width and Height are the image's size in pixels.
	Width  int `json:"w"`
	Height int `json:"h"`
	// Time is when the browser drew the image, in Unix milliseconds.
	Time int64 `json:"ts"`
}

// BrowserTab is one open page.
type BrowserTab struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

// BrowserState is what the browser shows: whether it runs, its tabs and the
// tab the view follows.
type BrowserState struct {
	Running bool         `json:"running"`
	Tabs    []BrowserTab `json:"tabs,omitempty"`
	Active  string       `json:"active,omitempty"`
}

// BrowserViewConfig sets the largest image the view sends and its JPEG
// quality, from 1 to 100. Zero values keep the view's defaults.
type BrowserViewConfig struct {
	MaxWidth  int `json:"max_w,omitempty"`
	MaxHeight int `json:"max_h,omitempty"`
	Quality   int `json:"quality,omitempty"`
}

// BrowserStatus reports whether the session's browser runs, in an
// EventBrowser event.
type BrowserStatus struct {
	Running bool `json:"running"`
}

// WriteBrowserFrame writes one browser view frame.
func WriteBrowserFrame(w io.Writer, kind byte, payload []byte) error {
	return writeFrame(w, kind, payload, MaxBrowserFrame)
}

// ReadBrowserFrame reads one browser view frame. It returns io.EOF only
// between frames.
func ReadBrowserFrame(r io.Reader) (byte, []byte, error) {
	return readFrame(r, MaxBrowserFrame)
}

// ImagePayload encodes a BrowserFrame payload.
func ImagePayload(h BrowserFrameHeader, jpeg []byte) ([]byte, error) {
	head, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 4+len(head)+len(jpeg))
	binary.BigEndian.PutUint32(out[:4], uint32(len(head)))
	copy(out[4:], head)
	copy(out[4+len(head):], jpeg)
	return out, nil
}

// ParseImage decodes a BrowserFrame payload.
func ParseImage(p []byte) (BrowserFrameHeader, []byte, error) {
	var h BrowserFrameHeader
	if len(p) < 4 {
		return h, nil, fmt.Errorf("%w: short image header", errFrame)
	}
	n := binary.BigEndian.Uint32(p[:4])
	if uint64(n) > uint64(len(p)-4) {
		return h, nil, fmt.Errorf("%w: image header of %d bytes", errFrame, n)
	}
	if err := json.Unmarshal(p[4:4+n], &h); err != nil {
		return h, nil, fmt.Errorf("%w: %v", errFrame, err)
	}
	return h, p[4+n:], nil
}

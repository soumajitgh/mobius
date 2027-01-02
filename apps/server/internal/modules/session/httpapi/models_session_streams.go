package httpapi

import (
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type SessionStreamFrame struct {
	_ struct{} `doc:"JSON frame sent over the /api/v1/sessions/{sessionId}/stream WebSocket."`

	Event     *SessionEvent           `json:"event,omitempty"`
	Frame     SessionStreamFrameFrame `json:"frame"`
	LatestSeq *int64                  `json:"latest_sequence,omitempty"`
	Session   *Session                `json:"session,omitempty"`
}

type SessionStreamFrameFrame string

const (
	Snapshot  SessionStreamFrameFrame = "snapshot"
	Event     SessionStreamFrameFrame = "event"
	Delta     SessionStreamFrameFrame = "delta"
	Transient SessionStreamFrameFrame = "transient"
	Status    SessionStreamFrameFrame = "status"
)

var sessionStreamFrameFrameValues = []SessionStreamFrameFrame{Snapshot, Event, Delta, Transient, Status}

// Valid reports whether the value is a known SessionStreamFrameFrame.
func (v SessionStreamFrameFrame) Valid() bool {
	return slices.Contains(sessionStreamFrameFrameValues, v)
}

func (SessionStreamFrameFrame) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(sessionStreamFrameFrameValues)
}

type BrowserTab struct {
	Id    string `json:"id"`
	Title string `json:"title"`
	Url   string `json:"url"`
}

type BrowserState struct {
	_ struct{} `doc:"What the session's browser shows. The view follows the tab the agent most recently opened or navigated; active names it."`

	Active  *string      `json:"active,omitempty" doc:"ID of the tab the frames show; absent while no tab is open."`
	Running bool         `json:"running"`
	Tabs    []BrowserTab `json:"tabs"`
}

type BrowserImage struct {
	_ struct{} `doc:"One JPEG picture of the followed tab."`

	Data   []byte    `json:"data" format:"byte" doc:"Base64 JPEG."`
	Height int       `json:"height"`
	Tab    string    `json:"tab"`
	Time   time.Time `json:"time" doc:"When the browser drew the picture."`
	Width  int       `json:"width"`
}

type BrowserStreamFrame struct {
	_ struct{} `doc:"JSON frame sent over the /api/v1/sessions/{sessionId}/browser/stream WebSocket. The stream opens with the latest state and picture, then sends a state frame whenever the tabs change and an image frame each time the followed tab redraws."`

	Frame  BrowserStreamFrameFrame   `json:"frame"`
	Image  *BrowserImage             `json:"image,omitempty"`
	Reason *BrowserStreamFrameReason `json:"reason,omitempty"`
	State  *BrowserState             `json:"state,omitempty"`
}

type BrowserStreamFrameFrame string

const (
	State BrowserStreamFrameFrame = "state"
	Image BrowserStreamFrameFrame = "image"
	Ended BrowserStreamFrameFrame = "ended"
)

var browserStreamFrameFrameValues = []BrowserStreamFrameFrame{State, Image, Ended}

// Valid reports whether the value is a known BrowserStreamFrameFrame.
func (v BrowserStreamFrameFrame) Valid() bool {
	return slices.Contains(browserStreamFrameFrameValues, v)
}

func (BrowserStreamFrameFrame) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(browserStreamFrameFrameValues)
}

type BrowserStreamFrameReason string

const (
	NotRunning     BrowserStreamFrameReason = "not_running"
	SandboxStopped BrowserStreamFrameReason = "sandbox_stopped"
)

var browserStreamFrameReasonValues = []BrowserStreamFrameReason{NotRunning, SandboxStopped}

// Valid reports whether the value is a known BrowserStreamFrameReason.
func (v BrowserStreamFrameReason) Valid() bool {
	return slices.Contains(browserStreamFrameReasonValues, v)
}

func (BrowserStreamFrameReason) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(browserStreamFrameReasonValues)
}

type BrowserViewMode string

const (
	Thumbnail BrowserViewMode = "thumbnail"
	Full      BrowserViewMode = "full"
)

var browserViewModeValues = []BrowserViewMode{Thumbnail, Full}

// Valid reports whether the value is a known BrowserViewMode.
func (v BrowserViewMode) Valid() bool { return slices.Contains(browserViewModeValues, v) }

func (BrowserViewMode) Schema(r huma.Registry) *huma.Schema {
	s := httpkit.EnumSchema(browserViewModeValues)
	return httpkit.NamedSchema(r, "BrowserViewMode", s)
}

type BrowserStreamMessage struct {
	_ struct{} `doc:"JSON message a client sends over the browser stream. Without an Authorization header, the first message must be auth with an access token. Send mode to switch between thumbnail and full view."`

	Mode  *BrowserViewMode         `json:"mode,omitempty"`
	Token *string                  `json:"token,omitempty"`
	Type  BrowserStreamMessageType `json:"type"`
}

type BrowserStreamMessageType string

const (
	Auth BrowserStreamMessageType = "auth"
	Mode BrowserStreamMessageType = "mode"
)

var browserStreamMessageTypeValues = []BrowserStreamMessageType{Auth, Mode}

// Valid reports whether the value is a known BrowserStreamMessageType.
func (v BrowserStreamMessageType) Valid() bool {
	return slices.Contains(browserStreamMessageTypeValues, v)
}

func (BrowserStreamMessageType) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(browserStreamMessageTypeValues)
}

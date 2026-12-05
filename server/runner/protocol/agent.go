package protocol

import (
	"encoding/json"
	"regexp"
	"time"
)

const (
	AgentInitializePath = BasePath + "/agent/initialize"
	AgentStatusPath     = BasePath + "/agent/status"
	CapabilitiesPath    = BasePath + "/capabilities"
	SessionPath         = BasePath + "/agent/session"
	ResumePath          = BasePath + "/agent/resume"
	TurnsPath           = BasePath + "/agent/turns"
	InterruptPath       = BasePath + "/agent/interrupt"
	EventsPath          = BasePath + "/events"
	EventAckPath        = EventsPath + "/ack"

	Conflict             = "CONFLICT"
	Unavailable          = "UNAVAILABLE"
	CursorExpired        = "CURSOR_EXPIRED"
	MaxPromptBytes       = 64 << 10
	MaxAgentRequestBytes = 512 << 10
	MaxEventBytes        = 256 << 10
	EventSchemaVersion   = 1
)

var opaqueID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func ValidID(id string) bool { return opaqueID.MatchString(id) }

type Capabilities struct {
	ProtocolVersion int  `json:"protocol_version"`
	LoadSession     bool `json:"load_session"`
	ResumeSession   bool `json:"resume_session"`
	ModelSelection  bool `json:"model_selection"`
}

type Session struct {
	NativeID string `json:"native_id"`
}

type AgentStatus struct {
	State        string   `json:"state"`
	Failure      string   `json:"failure,omitempty"`
	Session      *Session `json:"session,omitempty"`
	ActiveTurnID string   `json:"active_turn_id,omitempty"`
	Spool        Stream   `json:"spool"`
}

type Content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type TurnRequest struct {
	TurnID  string    `json:"turn_id"`
	Content []Content `json:"content"`
}

type InterruptRequest struct {
	TurnID string `json:"turn_id"`
}

type Turn struct {
	TurnID           string `json:"turn_id"`
	Status           string `json:"status"`
	AcceptedSequence uint64 `json:"accepted_sequence"`
	StopReason       string `json:"stop_reason,omitempty"`
}

type Event struct {
	SchemaVersion  int             `json:"schema_version"`
	SandboxID      string          `json:"sandbox_id"`
	Generation     int64           `json:"generation"`
	SourceEpoch    string          `json:"source_epoch"`
	SourceSequence uint64          `json:"source_sequence"`
	TurnID         string          `json:"turn_id,omitempty"`
	Type           string          `json:"type"`
	OccurredAt     time.Time       `json:"occurred_at"`
	Payload        json.RawMessage `json:"payload"`
}

type Cursor struct {
	Generation     int64  `json:"generation"`
	SourceEpoch    string `json:"source_epoch"`
	SourceSequence uint64 `json:"source_sequence"`
}

type Stream struct {
	SandboxID     string `json:"sandbox_id"`
	Generation    int64  `json:"generation"`
	SourceEpoch   string `json:"source_epoch"`
	Acknowledged  uint64 `json:"acknowledged"`
	HighWater     uint64 `json:"high_water"`
	Bytes         int64  `json:"bytes"`
	Blocked       bool   `json:"blocked"`
	PriorRecovery bool   `json:"prior_recovery,omitempty"`
}

type EventFrame struct {
	Stream *Stream `json:"stream,omitempty"`
	Event  *Event  `json:"event,omitempty"`
}

type TurnOutcome struct {
	StopReason string `json:"stop_reason,omitempty"`
	Failure    string `json:"failure,omitempty"`
}

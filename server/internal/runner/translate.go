package runner

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

// translator turns ACP session updates into turn events.
type translator struct {
	out *emitter

	mu sync.Mutex
	// The message or thought chunks currently extend.
	chunkItem, chunkKind, chunkMessage string
	messages                           int
	tools                              map[string]*protocol.ToolCall
}

func newTranslator(out *emitter) *translator {
	return &translator{out: out, tools: map[string]*protocol.ToolCall{}}
}

type acpUpdate struct {
	Update struct {
		SessionUpdate string `json:"sessionUpdate"`
		// Message and thought chunks, which share content with tool calls.
		MessageID string `json:"messageId"`
		// Tool calls.
		ToolCallID string `json:"toolCallId"`
		acpToolFields
		// Plans.
		Entries []protocol.PlanEntry `json:"entries"`
	} `json:"update"`
}

// acpToolFields are the fields of an ACP tool call, as tool_call,
// tool_call_update and session/request_permission send them. A field that is
// left out did not change.
type acpToolFields struct {
	Title     *string         `json:"title"`
	Kind      *string         `json:"kind"`
	Status    *string         `json:"status"`
	Locations *[]acpLocation  `json:"locations"`
	Content   json.RawMessage `json:"content"`
	RawOutput json.RawMessage `json:"rawOutput"`
}

// apply updates tool with the fields that were sent.
func (f acpToolFields) apply(tool *protocol.ToolCall) {
	if f.Title != nil {
		tool.Title = *f.Title
	}
	if f.Kind != nil && *f.Kind != "" {
		tool.Kind = *f.Kind
	}
	if f.Status != nil && *f.Status != "" {
		tool.Status = *f.Status
	}
	if f.Locations != nil {
		tool.Locations = locationPaths(*f.Locations)
	}
	if len(f.Content) > 0 && string(f.Content) != "null" {
		var content []acpToolContent
		if json.Unmarshal(f.Content, &content) == nil {
			tool.Content = toolContent(content)
		}
	}
	// Some harnesses send a tool's output only as raw output.
	if len(tool.Content) == 0 {
		if output := rawOutput(f.RawOutput); output != "" {
			kind := "text"
			if tool.Kind == "execute" {
				kind = "terminal"
			}
			tool.Content = []protocol.ToolContent{{Type: kind, Text: output}}
		}
	}
}

// newToolCall is the state of a tool call before any field is applied.
func newToolCall() *protocol.ToolCall {
	return &protocol.ToolCall{Kind: "other", Status: "pending"}
}

type acpLocation struct {
	Path string `json:"path"`
}

type acpContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
	URI  string `json:"uri"`
}

type acpToolContent struct {
	Type    string          `json:"type"`
	Content acpContentBlock `json:"content"`
	Path    string          `json:"path"`
	OldText *string         `json:"oldText"`
	NewText string          `json:"newText"`
}

func (t *translator) update(params json.RawMessage) {
	var n acpUpdate
	if json.Unmarshal(params, &n) != nil {
		return
	}
	u := n.Update
	t.mu.Lock()
	defer t.mu.Unlock()
	switch u.SessionUpdate {
	case "agent_message_chunk":
		t.chunk(protocol.ChunkMessage, u.MessageID, u.Content)
	case "agent_thought_chunk":
		t.chunk(protocol.ChunkThought, u.MessageID, u.Content)
	case "tool_call", "tool_call_update":
		if u.ToolCallID == "" {
			return
		}
		t.chunkItem = ""
		tool := t.tools[u.ToolCallID]
		if tool == nil || u.SessionUpdate == "tool_call" {
			tool = newToolCall()
			t.tools[u.ToolCallID] = tool
		}
		u.apply(tool)
		state := *tool
		state.Locations = append([]string(nil), tool.Locations...)
		state.Content = append([]protocol.ToolContent(nil), tool.Content...)
		t.out.emit(protocol.Event{Type: protocol.EventToolCall, Item: "tool-" + u.ToolCallID, Tool: &state})
	case "plan":
		t.chunkItem = ""
		t.out.emit(protocol.Event{Type: protocol.EventPlan, Item: "plan", Plan: u.Entries})
	}
}

// breakMessage makes the next chunk start a new message, as a permission
// request between two chunks does.
func (t *translator) breakMessage() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.chunkItem = ""
}

// chunk extends the current message, or starts a new one when the kind or
// the harness's message ID changes, or something else came in between.
func (t *translator) chunk(kind, messageID string, content json.RawMessage) {
	var block acpContentBlock
	if json.Unmarshal(content, &block) != nil || block.Type != "text" || block.Text == "" {
		return
	}
	if t.chunkItem == "" || t.chunkKind != kind || (messageID != "" && messageID != t.chunkMessage) {
		t.messages++
		t.chunkItem = fmt.Sprintf("%s-%d", kind, t.messages)
		t.chunkKind, t.chunkMessage = kind, messageID
	}
	t.out.emit(protocol.Event{Type: protocol.EventChunk, Item: t.chunkItem, Kind: kind, Text: block.Text})
}

func toolContent(content []acpToolContent) []protocol.ToolContent {
	var out []protocol.ToolContent
	for _, c := range content {
		switch c.Type {
		case "content":
			text := c.Content.Text
			if c.Content.Type != "text" {
				text = c.Content.URI
			}
			if text != "" {
				out = append(out, protocol.ToolContent{Type: "text", Text: clip(text)})
			}
		case "diff":
			d := protocol.ToolContent{Type: "diff", Path: c.Path, NewText: clip(c.NewText)}
			if c.OldText != nil {
				d.OldText = clip(*c.OldText)
			}
			out = append(out, d)
		}
	}
	return out
}

// rawOutput finds the text of a tool's raw output, which some harnesses send
// instead of content.
func rawOutput(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return clip(text)
	}
	var fields struct {
		Output string `json:"output"`
	}
	if json.Unmarshal(raw, &fields) == nil {
		return clip(fields.Output)
	}
	return ""
}

func clip(s string) string {
	if len(s) <= maxContentText {
		return s
	}
	cut := maxContentText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// locationPaths returns the distinct paths of a tool's ACP locations, in
// order, skipping empty ones.
func locationPaths(locations []acpLocation) []string {
	var paths []string
	for _, l := range locations {
		if l.Path != "" && !slices.Contains(paths, l.Path) {
			paths = append(paths, l.Path)
		}
	}
	return paths
}

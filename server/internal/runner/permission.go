package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

// permissions forwards the harness's permission requests during a turn and
// waits for the server's answer. Like a desktop ACP client asking its user,
// the turn stays paused until the answer, a cancel, or the connection ends.
type permissions struct {
	out *emitter

	mu      sync.Mutex
	n       int
	pending map[string]*pendingPermission
}

type pendingPermission struct {
	options []protocol.PermissionOption
	answer  chan string
}

func newPermissions(out *emitter) *permissions {
	return &permissions{out: out, pending: map[string]*pendingPermission{}}
}

type acpPermissionRequest struct {
	ToolCall struct {
		ToolCallID string          `json:"toolCallId"`
		Title      *string         `json:"title"`
		Kind       *string         `json:"kind"`
		Status     *string         `json:"status"`
		Locations  *[]acpLocation  `json:"locations"`
		Content    json.RawMessage `json:"content"`
	} `json:"toolCall"`
	Options []struct {
		OptionID string `json:"optionId"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
	} `json:"options"`
}

// request reports a permission request and returns the ACP outcome once it
// is answered.
func (p *permissions) request(ctx context.Context, params json.RawMessage) any {
	var req acpPermissionRequest
	if json.Unmarshal(params, &req) != nil || len(req.Options) == 0 {
		return refusePermission(params)
	}
	tool := protocol.ToolCall{Kind: "other", Status: "pending"}
	t := req.ToolCall
	if t.Title != nil {
		tool.Title = *t.Title
	}
	if t.Kind != nil && *t.Kind != "" {
		tool.Kind = *t.Kind
	}
	if t.Locations != nil {
		for _, l := range *t.Locations {
			if l.Path != "" && !contains(tool.Locations, l.Path) {
				tool.Locations = append(tool.Locations, l.Path)
			}
		}
	}
	var content []acpToolContent
	if len(t.Content) > 0 && json.Unmarshal(t.Content, &content) == nil {
		tool.Content = toolContent(content)
	}
	pending := &pendingPermission{answer: make(chan string, 1)}
	for _, o := range req.Options {
		pending.options = append(pending.options, protocol.PermissionOption{ID: o.OptionID, Name: o.Name, Kind: o.Kind})
	}
	p.mu.Lock()
	p.n++
	item := fmt.Sprintf("permission-%d", p.n)
	p.pending[item] = pending
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, item)
		p.mu.Unlock()
	}()

	p.out.emit(protocol.Event{Type: protocol.EventPermissionRequested, Item: item, Tool: &tool, Options: pending.options})
	var option string
	select {
	case option = <-pending.answer:
	case <-ctx.Done():
	}
	if option == "" {
		p.out.emit(protocol.Event{Type: protocol.EventPermissionResolved, Item: item, Outcome: "cancelled"})
		return map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}
	}
	p.out.emit(protocol.Event{Type: protocol.EventPermissionResolved, Item: item, Option: option})
	return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": option}}
}

// reply answers a pending request with one of its options. It reports
// whether the request was pending and offered the option.
func (p *permissions) reply(item, option string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	pending := p.pending[item]
	if pending == nil {
		return false
	}
	for _, o := range pending.options {
		if o.ID == option {
			select {
			case pending.answer <- option:
			default:
			}
			return true
		}
	}
	return false
}

// cancelAll answers every pending request as cancelled, as ACP requires once
// a turn is cancelled.
func (p *permissions) cancelAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pending := range p.pending {
		select {
		case pending.answer <- "":
		default:
		}
	}
}

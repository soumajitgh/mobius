package runner

import (
	"encoding/json"
	"sync"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/secretstore"
)

// maxContentText bounds one text or diff side the runner reports, so one tool
// output cannot make an event line unbounded.
const maxContentText = 256 << 10

// emitter writes events from the turn and the harness's notifications.
type emitter struct {
	mu       sync.Mutex
	enc      *json.Encoder
	redactor *secretstore.Redactor
}

func (e *emitter) setRedactor(r *secretstore.Redactor) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.redactor = r
}

func (e *emitter) emit(event protocol.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.redactor.Empty() {
		event = redactEvent(event, e.redactor)
	}
	_ = e.enc.Encode(event)
}

func redactEvent(ev protocol.Event, r *secretstore.Redactor) protocol.Event {
	ev.Error = r.Mask(ev.Error)
	ev.Text = r.Mask(ev.Text)
	if ev.Tool != nil {
		tool := *ev.Tool
		tool.Title = r.Mask(tool.Title)
		if len(tool.Locations) > 0 {
			locs := make([]string, len(tool.Locations))
			for i, l := range tool.Locations {
				locs[i] = r.Mask(l)
			}
			tool.Locations = locs
		}
		if len(tool.Content) > 0 {
			content := make([]protocol.ToolContent, len(tool.Content))
			for i, c := range tool.Content {
				c.Text = r.Mask(c.Text)
				c.Path = r.Mask(c.Path)
				c.OldText = r.Mask(c.OldText)
				c.NewText = r.Mask(c.NewText)
				content[i] = c
			}
			tool.Content = content
		}
		ev.Tool = &tool
	}
	if len(ev.Plan) > 0 {
		plan := make([]protocol.PlanEntry, len(ev.Plan))
		for i, p := range ev.Plan {
			p.Content = r.Mask(p.Content)
			plan[i] = p
		}
		ev.Plan = plan
	}
	return ev
}

package session

import (
	"context"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

func (m *Manager) noteHarnessReady(ctx context.Context, id string, ready protocol.Event) {
	now := time.Now().UTC()
	var cmds []AvailableCommand
	if ready.Commands != nil {
		cmds = commandsFromProtocol(ready.Commands)
	}
	if ready.PromptCapabilities != nil && ready.Commands != nil {
		caps := capabilitiesFromProtocol(*ready.PromptCapabilities)
		err := m.db.WithContext(ctx).
			Model(&sessionRecord{}).
			Where("id = ?", id).
			Updates(map[string]any{
				"harness":                  ready.Harness,
				"harness_session_id":       ready.HarnessSession,
				"commands_json":            marshalJSONOr(cmds, "[]"),
				"prompt_capabilities_json": marshalJSONOr(caps, "{}"),
				"updated_at":               formatTime(now),
			}).Error
		if err != nil {
			m.logger.Warnw("record session harness ready", "session", id, "error", err)
		}
		m.publish(id, Event{Type: EventCommandsUpdated, Transient: true, Commands: cmds, Time: now})
		m.publish(id, Event{Type: EventStatusChanged, Transient: true, Text: string(Ready), Time: now})
		return
	}
	if ready.PromptCapabilities != nil {
		caps := capabilitiesFromProtocol(*ready.PromptCapabilities)
		err := m.db.WithContext(ctx).
			Model(&sessionRecord{}).
			Where("id = ?", id).
			Updates(map[string]any{
				"harness":                  ready.Harness,
				"harness_session_id":       ready.HarnessSession,
				"prompt_capabilities_json": marshalJSONOr(caps, "{}"),
				"updated_at":               formatTime(now),
			}).Error
		if err != nil {
			m.logger.Warnw("record session harness capabilities", "session", id, "error", err)
		}
		m.publish(id, Event{Type: EventStatusChanged, Transient: true, Text: string(Ready), Time: now})
		return
	}
	err := m.db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"harness":            ready.Harness,
			"harness_session_id": ready.HarnessSession,
			"updated_at":         formatTime(now),
		}).Error
	if err != nil {
		m.logger.Warnw("record session harness", "session", id, "error", err)
	}
}

func (m *Manager) noteCommands(id string, protoCmds []protocol.AvailableCommand) {
	cmds := commandsFromProtocol(protoCmds)
	now := time.Now().UTC()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), 5*time.Second)
	defer cancel()
	if err := updateSessionCommands(ctx, m.db, id, cmds, now); err != nil {
		m.logger.Warnw("record session commands", "session", id, "error", err)
	}
	m.publish(id, Event{Type: EventCommandsUpdated, Transient: true, Commands: cmds, Time: now})
}

func commandsFromProtocol(in []protocol.AvailableCommand) []AvailableCommand {
	out := make([]AvailableCommand, 0, len(in))
	for _, c := range in {
		out = append(out, AvailableCommand{
			Name:        c.Name,
			Description: c.Description,
			InputHint:   c.InputHint,
		})
	}
	return out
}

func capabilitiesFromProtocol(in protocol.PromptCapabilities) PromptCapabilities {
	return PromptCapabilities{
		Image:           in.Image,
		Audio:           in.Audio,
		EmbeddedContext: in.EmbeddedContext,
	}
}

func referencesToProtocol(in []FileReference) []protocol.FileReference {
	if len(in) == 0 {
		return nil
	}
	out := make([]protocol.FileReference, len(in))
	for i, r := range in {
		out[i] = protocol.FileReference{Path: r.Path, Kind: r.Kind}
	}
	return out
}

func imagesToProtocol(in []ImageAttachment) []protocol.ImageAttachment {
	if len(in) == 0 {
		return nil
	}
	out := make([]protocol.ImageAttachment, len(in))
	for i, img := range in {
		out[i] = protocol.ImageAttachment{
			ID:       img.ID,
			MimeType: img.MimeType,
			Filename: img.Filename,
			Name:     img.Name,
			Size:     img.Size,
			Width:    img.Width,
			Height:   img.Height,
		}
	}
	return out
}

// Running reports whether a turn runs in the session now.
func (m *Manager) Running(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, running := m.turns[id]
	return running
}

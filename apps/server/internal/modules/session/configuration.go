package session

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"gorm.io/gorm"
)

type Patch struct {
	Title, ProfileID *string
	Approval         *Approval
	Starred          *bool
}

func (m *Manager) SetProfile(ctx context.Context, id, profileID string) error {
	return m.Patch(ctx, id, Patch{ProfileID: &profileID})
}

func (m *Manager) SetApproval(ctx context.Context, id string, approval Approval) error {
	return m.Patch(ctx, id, Patch{Approval: &approval})
}

// Patch validates the final configuration and persists the row and its
// transcript events together before touching a live harness.
func (m *Manager) Patch(ctx context.Context, id string, p Patch) error {
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	original := *s
	values := map[string]any{}
	now := time.Now().UTC()
	if p.Title != nil {
		title := strings.Join(strings.Fields(*p.Title), " ")
		if title == "" || utf8.RuneCountInString(title) > MaxTitleLength || strings.IndexFunc(title, unicode.IsControl) >= 0 {
			return ErrInvalid
		}
		values["title"] = title
	}
	if p.Starred != nil {
		values["starred_at"] = ""
		if *p.Starred {
			values["starred_at"] = gorm.Expr("CASE WHEN starred_at='' THEN ? ELSE starred_at END", formatTime(now))
		}
	}
	var events []*Event
	var launch protocol.StartRequest
	if p.Approval != nil {
		s.Approval = *p.Approval
	}
	if p.ProfileID != nil {
		s.ProfileID = *p.ProfileID
	}
	changing := s.Approval != original.Approval || s.ProfileID != original.ProfileID
	if changing {
		hn, err := m.harnessFor(*s)
		if err != nil {
			return err
		}
		if !s.Approval.valid() || hn.Approves(s.Approval) != nil {
			return ErrInvalid
		}
		if s.ProfileID != original.ProfileID {
			if !llm.ValidID(s.ProfileID) {
				return ErrInvalid
			}
			resolved, err := m.profiles.ResolveProfile(ctx, s.OwnerID, s.ProfileID)
			if err != nil || hn.Supports(resolved.Connection.Metadata, resolved.Profile) != nil {
				return ErrInvalid
			}
			launch, err = hn.Launch(resolved, LaunchOptions{Approval: s.Approval})
			if err != nil {
				return ErrInvalid
			}
			values["profile_id"] = s.ProfileID
			events = append(events, &Event{Type: EventProfileChanged, Profile: profileRef(resolved)})
		} else {
			launch, _, _ = m.harnessLaunch(ctx, *s)
		}
		if s.Approval != original.Approval {
			values["approval"] = string(s.Approval)
			events = append(events, &Event{Type: EventApprovalChanged, Text: string(s.Approval)})
		}
	}
	if len(values) == 0 {
		return nil
	}
	values["updated_at"] = formatTime(now)
	launch.Session = id
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return errors.New("sessions are shutting down")
	}
	if changing && m.busy(id) {
		m.mu.Unlock()
		return ErrBusy
	}
	err = m.commitEvents(ctx, id, func(tx *gorm.DB) error {
		q := tx.Model(&sessionRecord{}).Where("id=?", id)
		if changing {
			q = q.Where("profile_id=? AND approval=?", original.ProfileID, original.Approval)
		}
		result := q.Updates(values)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrBusy
		}
		return nil
	}, events...)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	if title, ok := values["title"].(string); ok {
		m.publish(id, Event{Type: EventTitleChanged, Text: title, Transient: true, Time: now})
	}
	if !changing {
		m.mu.Unlock()
		return nil
	}
	m.switching[id] = true
	h := m.liveHost(id)
	m.holdHost(h)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.switching, id)
		if current := m.liveHost(id); current != nil {
			m.armIdle(id, current)
		}
		m.mu.Unlock()
	}()

	// Refresh any running web editor so it picks up the updated profile/model.
	m.closeEditor(id)
	if h == nil {
		return nil
	}
	m.mu.Lock()
	from := h.launch
	m.mu.Unlock()
	switch {
	case launch.Model != "" && liveSwitch(from, launch) && from.Model == launch.Model:
	case launch.Model != "" && liveSwitch(from, launch):
		m.setModel(id, h, launch)
	default:
		// The harness reads its configuration and key when it starts; the
		// next turn starts it again with the new launch.
		if m.dropHostIf(id, h) {
			m.wg.Add(1)
			go func() {
				defer m.wg.Done()
				h.stop()
			}()
		}
	}
	return nil
}

// harnessLaunch resolves the session's LLM profile into the harness launch, or
// returns the problem to show.
func (m *Manager) harnessLaunch(ctx context.Context, s Session) (protocol.StartRequest, *ProfileRef, string) {
	profile, err := m.profiles.ResolveProfile(ctx, s.OwnerID, s.ProfileID)
	if err != nil {
		if errors.Is(err, llm.ErrNotFound) {
			return protocol.StartRequest{}, nil, "This model is unavailable. Choose another model."
		}
		if signedOut, ok := errors.AsType[llm.SignInRequiredError](err); ok {
			return protocol.StartRequest{}, &ProfileRef{ID: s.ProfileID}, signedOut.Name() + " is signed out. Reconnect it in Settings, or choose another model."
		}
		m.logger.Warnw("resolve session profile", "session", s.ID, "error", err)
		return protocol.StartRequest{}, &ProfileRef{ID: s.ProfileID}, "This model is unavailable. Choose another model."
	}
	h, err := m.harnessFor(s)
	if err != nil {
		return protocol.StartRequest{}, profileRef(profile), "The session's harness is unavailable on this server."
	}
	launch, err := h.Launch(profile, LaunchOptions{Approval: s.Approval})
	if err != nil {
		return protocol.StartRequest{}, profileRef(profile), "The session's LLM profile cannot run in a sandbox: " + err.Error() + "."
	}
	launch.Session = s.ID
	return launch, profileRef(profile), ""
}

func profileRef(p llm.ResolvedProfile) *ProfileRef {
	return &ProfileRef{ID: p.Profile.ID, Name: p.Profile.Name, Model: p.Profile.Model}
}

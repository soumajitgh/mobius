package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// SetProfile switches the session to another LLM profile of its owner. The
// next turn runs on it. It returns ErrBusy while the session starts, runs a
// turn or switches, and ErrInvalid for a profile the harness cannot run.
func (m *Manager) SetProfile(ctx context.Context, id, profileID string) error {
	if !llm.ValidID(profileID) {
		return fmt.Errorf("%w: choose an LLM profile", ErrInvalid)
	}
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.ProfileID == profileID {
		return nil
	}
	resolved, err := m.profiles.ResolveProfile(ctx, s.OwnerID, profileID)
	if err != nil {
		return fmt.Errorf("%w: the LLM profile is unavailable", ErrInvalid)
	}
	h, err := m.harnessFor(*s)
	if err != nil {
		return err
	}
	if err := h.Supports(resolved.Connection.Metadata, resolved.Profile); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	launch, err := h.Launch(resolved, LaunchOptions{Approval: s.Approval})
	if err != nil {
		return fmt.Errorf("%w: the LLM profile cannot run in a sandbox: %s", ErrInvalid, err.Error())
	}
	return m.reconfigure(ctx, id, launch, "profile_id", profileID, Event{Type: EventProfileChanged, Profile: profileRef(resolved)})
}

// SetApproval changes when the session's harness asks before acting. The
// next turn runs with it. It returns ErrBusy as SetProfile does.
func (m *Manager) SetApproval(ctx context.Context, id string, approval Approval) error {
	if !approval.valid() {
		return fmt.Errorf("%w: unknown approval policy", ErrInvalid)
	}
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.Approval == approval {
		return nil
	}
	h, err := m.harnessFor(*s)
	if err != nil {
		return err
	}
	if err := h.Approves(approval); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	s.Approval = approval
	launch, _, problem := m.harnessLaunch(ctx, *s)
	if problem != "" {
		// The profile cannot run now; the policy still applies once it can.
		launch = protocol.StartRequest{}
	}
	return m.reconfigure(ctx, id, launch, "approval", string(approval), Event{Type: EventApprovalChanged, Text: string(approval)})
}

// reconfigure changes one session setting between turns: it stores column
// = value, records e, and moves a running harness to launch, in place when
// only the model changes and by starting it again otherwise. An empty
// launch stops a running harness.
func (m *Manager) reconfigure(ctx context.Context, id string, launch protocol.StartRequest, column, value string, e Event) error {
	launch.Session = id
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return errors.New("sessions are shutting down")
	}
	if m.busy(id) {
		m.mu.Unlock()
		return ErrBusy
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

	// column is one of this package's constant names, never input.
	if err := m.db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ?", id).
		Updates(map[string]any{
			column:       value,
			"updated_at": formatTime(time.Now()),
		}).Error; err != nil {
		return err
	}
	if _, err := m.record(ctx, id, e); err != nil {
		return err
	}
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

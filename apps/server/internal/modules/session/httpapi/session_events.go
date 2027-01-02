package httpapi

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

// sessionEventView converts a domain session.Event into the JSON API model,
// clipping oversized outputs to keep mobile payloads bounded.
func sessionEventView(sessionID string, e session.Event) SessionEvent {
	out := SessionEvent{
		Seq:  e.Seq,
		Type: string(e.Type),
		Time: e.Time.UTC(),
	}
	if e.ItemID != "" {
		id := e.ItemID
		out.ItemId = &id
	}
	if e.Text != "" {
		text, truncated := clipEventText(e.Text)
		out.Text = &text
		if truncated {
			t := true
			out.Truncated = &t
		}
	}
	if e.Delta {
		d := true
		out.Delta = &d
	}
	if e.Transient {
		tr := true
		out.Transient = &tr
	}
	if e.StopReason != "" {
		sr := e.StopReason
		out.StopReason = &sr
	}
	if e.Profile != nil {
		ref := &SessionProfileRef{Id: e.Profile.ID}
		if e.Profile.Name != "" {
			name := e.Profile.Name
			ref.Name = &name
		}
		if e.Profile.Model != "" {
			model := e.Profile.Model
			ref.Model = &model
		}
		out.Profile = ref
	}
	if len(e.Plan) > 0 {
		plan := make([]SessionPlanEntry, 0, len(e.Plan))
		for _, entry := range e.Plan {
			item := SessionPlanEntry{Content: entry.Content}
			if entry.Status != "" {
				st := entry.Status
				item.Status = &st
			}
			if entry.Priority != "" {
				pr := entry.Priority
				item.Priority = &pr
			}
			plan = append(plan, item)
		}
		out.Plan = &plan
	}
	if len(e.References) > 0 {
		refs := make([]SessionFileReference, 0, len(e.References))
		for _, r := range e.References {
			refs = append(refs, SessionFileReference{
				Path: r.Path,
				Kind: SessionFileReferenceKind(r.Kind),
			})
		}
		out.References = &refs
	}
	if len(e.Images) > 0 {
		imgs := make([]SessionAttachment, 0, len(e.Images))
		for _, img := range e.Images {
			imgs = append(imgs, sessionAttachmentView(sessionID, img))
		}
		out.Images = &imgs
	}
	if len(e.Commands) > 0 {
		cmds := sessionCommandViews(e.Commands)
		out.Commands = &cmds
	}
	if e.Browser != nil {
		out.Browser = &SessionBrowserStatus{Running: e.Browser.Running}
	}
	if e.Permission != nil {
		opts := make([]SessionPermissionOption, 0, len(e.Permission.Options))
		for _, o := range e.Permission.Options {
			opts = append(opts, SessionPermissionOption{
				Id:     o.ID,
				Name:   o.Name,
				Kind:   o.Kind,
				Allows: o.Allows(),
			})
		}
		perm := &SessionPermission{Options: opts}
		if e.Permission.Selected != "" {
			sel := e.Permission.Selected
			perm.Selected = &sel
		}
		if e.Permission.Cancelled {
			c := true
			perm.Cancelled = &c
		}
		out.Permission = perm
	}
	if e.Tool != nil {
		tc := &SessionToolCall{}
		if e.Tool.Title != "" {
			title := e.Tool.Title
			tc.Title = &title
		}
		if e.Tool.Kind != "" {
			kind := e.Tool.Kind
			tc.Kind = &kind
		}
		if e.Tool.Status != "" {
			status := e.Tool.Status
			tc.Status = &status
		}
		if len(e.Tool.Locations) > 0 {
			locs := slices.Clone(e.Tool.Locations)
			tc.Locations = &locs
		}
		if len(e.Tool.Content) > 0 {
			content := make([]SessionToolContent, 0, len(e.Tool.Content))
			for _, c := range e.Tool.Content {
				item := SessionToolContent{Type: SessionToolContentType(c.Type)}
				if c.Text != "" {
					text, truncated := clipEventText(c.Text)
					item.Text = &text
					if truncated {
						t := true
						item.Truncated = &t
					}
				}
				if c.Path != "" {
					p := c.Path
					item.Path = &p
				}
				if c.OldText != "" {
					old, _ := clipEventText(c.OldText)
					item.OldText = &old
				}
				if c.NewText != "" {
					nw, _ := clipEventText(c.NewText)
					item.NewText = &nw
				}
				content = append(content, item)
			}
			tc.Content = &content
		}
		out.Tool = tc
	}
	return out
}

func clipEventText(s string) (string, bool) {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= maxEventTextBytes {
		return s, false
	}
	cut := maxEventTextBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// sessionHarnessKind returns the session's harness kind; sessions created
// before harness kinds existed run OpenCode.
func sessionHarnessKind(s session.Session) string {
	if s.HarnessKind == "" {
		return session.DefaultHarness
	}
	return s.HarnessKind
}

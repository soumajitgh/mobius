package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
)

// HarnessVersions manages the installed harness versions. harness.Service
// implements it.
type HarnessVersions interface {
	Statuses() map[string]harness.Status
	Update(kind string) error
	UsePrevious(ctx context.Context, kind string) error
	SetAutoUpdate(ctx context.Context, kind string, on bool) error
}

const harnessVersionsPath = llmPagePath + "#harness-versions"

// harnessLogos are the logos of the harnesses that have one.
var harnessLogos = map[string]string{session.HarnessCodex: "openai", session.HarnessClaude: "claude", session.HarnessAntigravity: "antigravity"}

func (a llmAdmin) harnessVersionRoutes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.Get("/settings/harness/versions", a.pollHarnessVersions)
	action := func(path string, do func(r *http.Request, kind string) error) {
		r.With(limit).Post("/settings/harness/{kind}/"+path, func(w http.ResponseWriter, r *http.Request) {
			err := do(r, chi.URLParam(r, "kind"))
			switch {
			case errors.Is(err, harness.ErrUnknown):
				Error(w, r, http.StatusNotFound)
				return
			case errors.Is(err, harness.ErrBusy), errors.Is(err, harness.ErrNoPrevious):
				// The page was out of date; the redirect shows the current state.
			case err != nil:
				a.logger.Errorw("change harness version", "action", path, "error", err)
				Error(w, r, http.StatusServiceUnavailable)
				return
			}
			redirectAdmin(w, r, harnessVersionsPath)
		})
	}
	action("update", func(_ *http.Request, kind string) error { return a.versions.Update(kind) })
	action("previous", func(r *http.Request, kind string) error { return a.versions.UsePrevious(r.Context(), kind) })
	action("auto-update/on", func(r *http.Request, kind string) error { return a.versions.SetAutoUpdate(r.Context(), kind, true) })
	action("auto-update/off", func(r *http.Request, kind string) error { return a.versions.SetAutoUpdate(r.Context(), kind, false) })
}

// pollHarnessVersions renders the section again once an update ends or starts.
func (a llmAdmin) pollHarnessVersions(w http.ResponseWriter, r *http.Request) {
	if !isHTMX(r) {
		redirectAdmin(w, r, harnessVersionsPath)
		return
	}
	versions := a.harnessVersions(time.Now())
	if settingsview.UpdatingHarnesses(versions) == r.URL.Query().Get("updating") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	a.render(w, r, http.StatusOK, settingsview.HarnessVersions(versions))
}

func (a llmAdmin) harnessVersions(now time.Time) []settingsview.HarnessVersion {
	statuses := a.versions.Statuses()
	var out []settingsview.HarnessVersion
	for _, kind := range session.HarnessKinds {
		s, ok := statuses[kind]
		if !ok {
			continue
		}
		row := settingsview.HarnessVersion{
			ID: kind, Name: session.HarnessLabel(kind), Version: s.Version, Updating: s.Updating,
			Details: harnessVersionDetails(s, now), Error: s.Error, AutoUpdate: s.AutoUpdate,
		}
		if key := harnessLogos[kind]; key != "" {
			row.Logo = logo(key)
		}
		if s.CanRevert {
			row.Previous = s.Previous
		}
		if s.Newer && !s.Updating && s.Error == "" {
			row.Notice = harnessVersionNotice(s)
		}
		out = append(out, row)
	}
	return out
}

func harnessVersionDetails(s harness.Status, now time.Time) string {
	var parts []string
	if s.Version == "" {
		parts = append(parts, "Uses the version in the sandbox image")
	} else if s.Bundled {
		parts = append(parts, "Included in the sandbox image")
	}
	if s.AutoUpdate {
		parts = append(parts, "Updates automatically")
	} else {
		parts = append(parts, "Automatic updates off")
	}
	if !s.CheckedAt.IsZero() {
		parts = append(parts, "Checked "+ago(now.Sub(s.CheckedAt)))
	}
	return strings.Join(parts, " · ")
}

func harnessVersionNotice(s harness.Status) string {
	switch {
	case s.Rejected != "":
		return fmt.Sprintf("Version %s is available but not in use. %s", s.Latest, s.Rejected)
	case s.AutoUpdate:
		return fmt.Sprintf("Version %s is available. It installs automatically a day after its release.", s.Latest)
	}
	return fmt.Sprintf("Version %s is available.", s.Latest)
}

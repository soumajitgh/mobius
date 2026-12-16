package web

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
	"go.uber.org/zap"
)

const devicesPath = "/web/devices"

type devicesAdmin struct {
	identity *identity.Service
	pairing  pairingAdmin
	logger   *zap.SugaredLogger
}

func (d devicesAdmin) routes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.Get("/devices", d.page)
	r.Get("/partials/devices", d.partial)
	r.With(limit).Post("/devices/{id}/rename", d.rename)
	r.With(limit).Post("/devices/{id}/unpair", d.unpair)
}

func (d devicesAdmin) page(w http.ResponseWriter, r *http.Request) {
	filter := normalizeDeviceFilter(r.URL.Query().Get("filter"))
	notice := ""
	switch r.URL.Query().Get("notice") {
	case "renamed":
		notice = "Device name updated."
	case "unpaired":
		notice = "Device unpaired and signed out."
	}
	view, err := d.buildView(r, filter, notice, "")
	if err != nil {
		if d.logger != nil {
			d.logger.Errorw("load devices page", "error", err)
		}
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	d.render(w, r, http.StatusOK, settingsview.DevicesPage(view))
}

func (d devicesAdmin) partial(w http.ResponseWriter, r *http.Request) {
	filter := normalizeDeviceFilter(r.URL.Query().Get("filter"))
	view, err := d.buildView(r, filter, "", "")
	if err != nil {
		if d.logger != nil {
			d.logger.Warnw("refresh devices partial", "error", err)
		}
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	d.render(w, r, http.StatusOK, settingsview.DevicesContent(view))
}

func (d devicesAdmin) rename(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	sessionID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	filter := normalizeDeviceFilter(r.PostForm.Get("filter"))
	name := r.PostForm.Get("name")
	principal := middleware.Principal(r)

	err = d.identity.RenameDevice(r.Context(), principal.User.ID, sessionID, name)
	if err != nil {
		var fields identity.Fields
		switch {
		case errors.As(err, &fields):
			msg := "Device name must be 80 characters or fewer without control characters."
			if r.Header.Get("HX-Request") == "true" {
				view, buildErr := d.buildView(r, filter, "", msg)
				if buildErr != nil {
					Error(w, r, http.StatusServiceUnavailable)
					return
				}
				d.render(w, r, http.StatusUnprocessableEntity, settingsview.DevicesContent(view))
				return
			}
			view, buildErr := d.buildView(r, filter, "", msg)
			if buildErr != nil {
				Error(w, r, http.StatusServiceUnavailable)
				return
			}
			d.render(w, r, http.StatusUnprocessableEntity, settingsview.DevicesPage(view))
			return
		case errors.Is(err, identity.ErrMissing):
			Error(w, r, http.StatusNotFound)
			return
		default:
			if d.logger != nil {
				d.logger.Errorw("rename device", "error", err)
			}
			Error(w, r, http.StatusServiceUnavailable)
			return
		}
	}

	if r.Header.Get("HX-Request") == "true" {
		view, buildErr := d.buildView(r, filter, "Device name updated.", "")
		if buildErr != nil {
			Error(w, r, http.StatusServiceUnavailable)
			return
		}
		d.render(w, r, http.StatusOK, settingsview.DevicesContent(view))
		return
	}
	redirectAdmin(w, r, devicesRedirectURL(filter, "renamed"))
}

func (d devicesAdmin) unpair(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	sessionID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	filter := normalizeDeviceFilter(r.PostForm.Get("filter"))
	principal := middleware.Principal(r)

	if err := d.identity.UnpairDevice(r.Context(), principal.User.ID, sessionID); err != nil {
		if errors.Is(err, identity.ErrMissing) {
			Error(w, r, http.StatusNotFound)
			return
		}
		if d.logger != nil {
			d.logger.Errorw("unpair device", "error", err)
		}
		Error(w, r, http.StatusServiceUnavailable)
		return
	}

	if sessionID == principal.Session {
		cookies(w, r, identity.Pair{})
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", "/web/signin")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		redirectAdmin(w, r, "/web/signin")
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		view, buildErr := d.buildView(r, filter, "Device unpaired and signed out.", "")
		if buildErr != nil {
			Error(w, r, http.StatusServiceUnavailable)
			return
		}
		d.render(w, r, http.StatusOK, settingsview.DevicesContent(view))
		return
	}
	redirectAdmin(w, r, devicesRedirectURL(filter, "unpaired"))
}

func (d devicesAdmin) buildView(r *http.Request, filter, notice, errMsg string) (settingsview.DevicesView, error) {
	principal := middleware.Principal(r)
	all, err := d.identity.ListDevices(r.Context(), principal.User.ID)
	if err != nil {
		return settingsview.DevicesView{}, err
	}
	now := time.Now().UTC()

	view := settingsview.DevicesView{
		Filter:     filter,
		Notice:     notice,
		Error:      errMsg,
		PartialURL: devicesPartialURL(filter),
		TotalCount: len(all),
	}

	if d.pairing.identity != nil {
		if pairView, pairErr := d.pairing.buildView(r, principal, false); pairErr == nil {
			view.Pairing = pairView
		}
	}

	for _, dev := range all {
		card := buildDeviceCard(dev, principal.Session, now)
		if card.Status == "active" {
			view.ActiveCount++
		}
		switch card.Kind {
		case identity.DeviceKindMobile:
			view.MobileCount++
		case identity.DeviceKindWeb:
			view.WebCount++
		}
		if matchesDeviceFilter(card.Kind, filter) {
			view.Devices = append(view.Devices, card)
		}
	}

	return view, nil
}

func (d devicesAdmin) render(w http.ResponseWriter, r *http.Request, status int, view templ.Component) {
	var body bytes.Buffer
	if err := view.Render(r.Context(), &body); err != nil {
		if d.logger != nil {
			d.logger.Errorw("render devices page", "error", err)
		}
		Error(w, r, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = body.WriteTo(w)
}

func buildDeviceCard(dev identity.Device, currentSession uuid.UUID, now time.Time) settingsview.DeviceCard {
	kind := effectiveDeviceKind(dev.Kind, dev.UserAgent)
	defaultName, clientSummary := describeUserAgent(dev.UserAgent, kind)
	displayName := dev.Name
	customName := true
	if displayName == "" {
		displayName = defaultName
		customName = false
	}

	lastSeen := dev.EffectiveLastSeen()
	sinceSeen := max(time.Duration(0), now.Sub(lastSeen))

	status := "idle"
	statusLabel := "Idle"
	switch {
	case dev.ActiveStreams > 0 || sinceSeen <= 2*time.Minute:
		status = "active"
		statusLabel = "Active now"
	case sinceSeen <= time.Hour:
		status = "recent"
		statusLabel = "Recently active"
	}

	lastSeenText := ago(sinceSeen)
	if dev.ActiveStreams > 0 {
		lastSeenText = "Live stream"
	} else if sinceSeen < time.Minute {
		lastSeenText = "Just now"
	}

	shortID := dev.ID.String()
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}

	ip := dev.IPAddress
	if ip == "" {
		ip = "Unknown"
	}

	lastAction := dev.LastAction
	if lastAction == "" {
		if !dev.LastUsedAt.IsZero() && dev.LastUsedAt.After(dev.CreatedAt.Add(time.Second)) {
			lastAction = "Session refreshed"
		} else {
			lastAction = "Connected"
		}
	}

	kindLabel := "Device"
	switch kind {
	case identity.DeviceKindMobile:
		kindLabel = "Mobile"
	case identity.DeviceKindWeb:
		kindLabel = "Web"
	case identity.DeviceKindAPI:
		kindLabel = "API"
	}

	pairedAgo := "Unknown"
	pairedExact := ""
	if !dev.CreatedAt.IsZero() {
		pairedAgo = ago(max(time.Duration(0), now.Sub(dev.CreatedAt)))
		pairedExact = dev.CreatedAt.UTC().Format("2006-01-02 15:04 UTC")
	}

	expiresIn := "Unknown"
	expiresExact := ""
	if !dev.ExpiresAt.IsZero() {
		expiresIn = formatUntil(dev.ExpiresAt.Sub(now))
		expiresExact = dev.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC")
	}

	return settingsview.DeviceCard{
		ID:            dev.ID.String(),
		ShortID:       shortID,
		Name:          displayName,
		CustomName:    customName,
		RawName:       dev.Name,
		Kind:          kind,
		KindLabel:     kindLabel,
		Current:       dev.ID == currentSession,
		Status:        status,
		StatusLabel:   statusLabel,
		LastSeen:      lastSeenText,
		LastSeenExact: lastSeen.UTC().Format("2006-01-02 15:04:05 UTC"),
		IPAddress:     ip,
		ClientSummary: clientSummary,
		UserAgent:     dev.UserAgent,
		LastAction:    lastAction,
		RequestCount:  dev.RequestCount,
		ActiveStreams: dev.ActiveStreams,
		PairedAgo:     pairedAgo,
		PairedExact:   pairedExact,
		ExpiresIn:     expiresIn,
		ExpiresExact:  expiresExact,
		RenameAction:  fmt.Sprintf("%s/%s/rename", devicesPath, dev.ID.String()),
		UnpairAction:  fmt.Sprintf("%s/%s/unpair", devicesPath, dev.ID.String()),
	}
}

func effectiveDeviceKind(kind, ua string) string {
	switch kind {
	case identity.DeviceKindMobile, identity.DeviceKindWeb, identity.DeviceKindAPI:
		return kind
	}
	lower := strings.ToLower(ua)
	switch {
	case strings.Contains(lower, "iphone"),
		strings.Contains(lower, "ipad"),
		strings.Contains(lower, "android"),
		strings.Contains(lower, "expo"),
		strings.Contains(lower, "cfnetwork"),
		strings.Contains(lower, "okhttp"),
		strings.Contains(lower, "mobius"):
		return identity.DeviceKindMobile
	case strings.Contains(lower, "mozilla/"):
		return identity.DeviceKindWeb
	default:
		return identity.DeviceKindAPI
	}
}

func describeUserAgent(ua, kind string) (defaultName, summary string) {
	lower := strings.ToLower(ua)

	var osName string
	switch {
	case strings.Contains(lower, "iphone"):
		osName = "iPhone"
	case strings.Contains(lower, "ipad"):
		osName = "iPad"
	case strings.Contains(lower, "android"):
		osName = "Android"
	case strings.Contains(lower, "mac os x") || strings.Contains(lower, "macintosh"):
		osName = "macOS"
	case strings.Contains(lower, "windows"):
		osName = "Windows"
	case strings.Contains(lower, "linux"):
		osName = "Linux"
	case strings.Contains(lower, "cfnetwork") || strings.Contains(lower, "darwin"):
		osName = "iOS"
	}

	var client string
	switch {
	case strings.Contains(lower, "edg/"):
		client = "Edge"
	case strings.Contains(lower, "firefox/"):
		client = "Firefox"
	case strings.Contains(lower, "chrome/") || strings.Contains(lower, "chromium/"):
		client = "Chrome"
	case strings.Contains(lower, "safari/") && !strings.Contains(lower, "chrome/"):
		client = "Safari"
	case strings.Contains(lower, "curl/"):
		client = "curl"
	case kind == identity.DeviceKindMobile:
		client = "Mobius app"
	}

	switch {
	case client != "" && osName != "":
		if kind == identity.DeviceKindMobile && (osName == "iPhone" || osName == "iPad" || osName == "Android" || osName == "iOS") {
			return osName, client + " · " + osName
		}
		return client + " on " + osName, client + " · " + osName
	case osName != "":
		return osName + " device", osName
	case client != "":
		return client, client
	}

	switch kind {
	case identity.DeviceKindMobile:
		return "Mobile device", "Mobius mobile app"
	case identity.DeviceKindWeb:
		return "Web browser", "Web dashboard"
	case identity.DeviceKindAPI:
		return "API client", "API client"
	default:
		return "Connected device", "Unknown client"
	}
}

func formatUntil(d time.Duration) string {
	if d <= 0 {
		return "expired"
	}
	switch {
	case d < time.Hour:
		return fmt.Sprintf("in %dm", max(1, int(d.Minutes())))
	case d < 48*time.Hour:
		return fmt.Sprintf("in %dh", int(d.Hours()))
	default:
		return fmt.Sprintf("in %dd", int(d.Hours()/24))
	}
}

func normalizeDeviceFilter(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case identity.DeviceKindMobile:
		return identity.DeviceKindMobile
	case identity.DeviceKindWeb:
		return identity.DeviceKindWeb
	default:
		return "all"
	}
}

func matchesDeviceFilter(kind, filter string) bool {
	if filter == "" || filter == "all" {
		return true
	}
	return kind == filter
}

func devicesPartialURL(filter string) string {
	if filter == "" || filter == "all" {
		return "/web/partials/devices"
	}
	return "/web/partials/devices?filter=" + url.QueryEscape(filter)
}

func devicesRedirectURL(filter, notice string) string {
	q := url.Values{}
	if filter != "" && filter != "all" {
		q.Set("filter", filter)
	}
	if notice != "" {
		q.Set("notice", notice)
	}
	if encoded := q.Encode(); encoded != "" {
		return devicesPath + "?" + encoded
	}
	return devicesPath
}

package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"go.uber.org/zap"
)

// DeviceRoutes mounts authenticated device management and pairing code
// issuance endpoints.
func DeviceRoutes(reads, writes chi.Router, s *identity.Service, logger *zap.SugaredLogger) {
	if s == nil {
		return
	}
	h := deviceHandlers{service: s, logger: logger}
	reads.Get("/api/v1/devices", h.list)
	writes.Patch("/api/v1/devices/{deviceId}", h.rename)
	writes.Delete("/api/v1/devices/{deviceId}", h.unpair)
	writes.Post("/api/v1/auth/pairing-code", h.issuePairingCode)
}

type deviceHandlers struct {
	service *identity.Service
	logger  *zap.SugaredLogger
}

func (h deviceHandlers) list(w http.ResponseWriter, r *http.Request) {
	filter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("filter")))
	switch filter {
	case "", "all", identity.DeviceKindMobile, identity.DeviceKindWeb, identity.DeviceKindAPI:
	default:
		writeFieldErrors(w, fieldErrors{"filter": "invalid"})
		return
	}
	principal := middleware.Principal(r)
	devices, err := h.service.ListDevices(r.Context(), principal.User.ID)
	if err != nil {
		if h.logger != nil {
			h.logger.Errorw("list devices", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}
	now := time.Now().UTC()
	out := make([]Device, 0, len(devices))
	for _, dev := range devices {
		view := buildDeviceView(dev, principal.Session, now)
		if filter != "" && filter != "all" && string(view.Kind) != filter {
			continue
		}
		out = append(out, view)
	}
	writeJSON(w, DeviceList{Devices: out})
}

func (h deviceHandlers) rename(w http.ResponseWriter, r *http.Request) {
	deviceID, err := uuid.Parse(chi.URLParam(r, "deviceId"))
	if err != nil {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	input, ok := decodeJSON[RenameDeviceInput](w, r)
	if !ok {
		return
	}
	principal := middleware.Principal(r)
	if err := h.service.RenameDevice(r.Context(), principal.User.ID, deviceID, input.Name); err != nil {
		writeIdentityError(w, err, "")
		return
	}
	devices, err := h.service.ListDevices(r.Context(), principal.User.ID)
	if err != nil {
		if h.logger != nil {
			h.logger.Errorw("reload renamed device", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}
	now := time.Now().UTC()
	for _, dev := range devices {
		if dev.ID == deviceID {
			writeJSON(w, buildDeviceView(dev, principal.Session, now))
			return
		}
	}
	WriteProblem(w, http.StatusNotFound, "not_found")
}

func (h deviceHandlers) unpair(w http.ResponseWriter, r *http.Request) {
	deviceID, err := uuid.Parse(chi.URLParam(r, "deviceId"))
	if err != nil {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	principal := middleware.Principal(r)
	if err := h.service.UnpairDevice(r.Context(), principal.User.ID, deviceID); err != nil {
		if errors.Is(err, identity.ErrMissing) {
			WriteProblem(w, http.StatusNotFound, "not_found")
			return
		}
		if h.logger != nil {
			h.logger.Errorw("unpair device", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeNoContent(w)
}

func (h deviceHandlers) issuePairingCode(w http.ResponseWriter, r *http.Request) {
	input, ok := decodeOptionalJSON[PairingCodeInput](w, r, defaultBodyLimit)
	if !ok {
		return
	}
	rotate := input.Rotate != nil && *input.Rotate
	principal := middleware.Principal(r)
	issued, err := h.service.IssuePairingCode(principal, rotate)
	if err != nil {
		writeIdentityError(w, err, "")
		return
	}
	serverURL := requestOriginURL(r)
	pairURI := fmt.Sprintf("mobius://pair?url=%s&code=%s", url.QueryEscape(serverURL), url.QueryEscape(issued.Code))
	writeJSON(w, PairingCodeResponse{
		Code:      issued.Code,
		ExpiresAt: issued.ExpiresAt.UTC(),
		ServerUrl: serverURL,
		PairUri:   pairURI,
	})
}

func requestOriginURL(r *http.Request) string {
	scheme := "http"
	if middleware.Secure(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func buildDeviceView(dev identity.Device, currentSession uuid.UUID, now time.Time) Device {
	kind := effectiveAPIDeviceKind(dev.Kind, dev.UserAgent)
	defaultName, clientSummary := describeAPIUserAgent(dev.UserAgent, kind)
	if dev.Model != "" {
		defaultName = dev.Model
		clientSummary = dev.Model
	}
	displayName := dev.Name
	customName := true
	if displayName == "" {
		displayName = defaultName
		customName = false
	}

	lastSeen := dev.EffectiveLastSeen().UTC()
	sinceSeen := max(time.Duration(0), now.Sub(lastSeen))

	status := DeviceStatusIdle
	switch {
	case dev.ActiveStreams > 0 || sinceSeen <= 2*time.Minute:
		status = DeviceStatusActive
	case sinceSeen <= time.Hour:
		status = DeviceStatusRecent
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

	out := Device{
		Id:            dev.ID,
		Name:          displayName,
		CustomName:    customName,
		RawName:       dev.Name,
		Kind:          DeviceKind(kind),
		Current:       dev.ID == currentSession,
		Status:        status,
		LastSeenAt:    lastSeen,
		CreatedAt:     dev.CreatedAt.UTC(),
		ExpiresAt:     dev.ExpiresAt.UTC(),
		IpAddress:     ip,
		ClientSummary: clientSummary,
		UserAgent:     dev.UserAgent,
		LastAction:    lastAction,
		RequestCount:  int64(dev.RequestCount),
		ActiveStreams: dev.ActiveStreams,
	}
	if dev.Model != "" {
		model := dev.Model
		out.Model = &model
	}
	return out
}

func effectiveAPIDeviceKind(kind, ua string) string {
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

func describeAPIUserAgent(ua, kind string) (defaultName, summary string) {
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
	case kind == identity.DeviceKindMobile:
		return "Mobile device", client
	case client != "":
		return client, client
	}

	switch kind {
	case identity.DeviceKindWeb:
		return "Web browser", "Web dashboard"
	case identity.DeviceKindAPI:
		return "API client", "API client"
	default:
		return "Connected device", "Unknown client"
	}
}

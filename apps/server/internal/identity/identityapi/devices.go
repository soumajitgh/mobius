package identityapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

// DeviceRoutes mounts authenticated device management and pairing code
// issuance endpoints.
func DeviceRoutes(reads, writes rest.Group, s *identity.Service, logger *zap.SugaredLogger) {
	if s == nil {
		return
	}
	h := deviceHandlers{service: s, logger: logger}
	rest.Register(reads, rest.Operation{
		ID: "listDevices", Method: http.MethodGet, Path: "/api/v1/devices", Tag: "Identity",
		Summary:     "List connected devices and browsers",
		Description: "Returns active paired mobile devices, web browsers, and API sessions for the signed-in account.",
		Returns:     "Connected device sessions.",
		Errors:      []int{http.StatusBadRequest},
		RawQuery:    true,
	}, h.list)
	rest.Register(writes, rest.Operation{
		ID: "renameDevice", Method: http.MethodPatch, Path: "/api/v1/devices/{deviceId}", Tag: "Identity",
		Summary:     "Rename a connected device",
		Description: "Sets or clears (when empty) the custom label for a connected device session.",
		Returns:     "Updated device session.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound},
	}, h.rename)
	rest.Register(writes, rest.Operation{
		ID: "unpairDevice", Method: http.MethodDelete, Path: "/api/v1/devices/{deviceId}", Tag: "Identity",
		Summary:     "Unpair a connected device",
		Description: "Revokes the target device session and its refresh tokens immediately.",
		Status:      http.StatusNoContent,
		Returns:     "Device unpaired.",
		Errors:      []int{http.StatusNotFound},
	}, h.unpair)
	rest.Register(writes, rest.Operation{
		ID: "issuePairingCode", Method: http.MethodPost, Path: "/api/v1/auth/pairing-code", Tag: "Identity",
		Summary: "Issue or rotate mobile pairing code",
		Description: "Returns the active short-lived pairing code for the signed-in session or rotates it when rotate " +
			"is true. Clients render pair_uri as a QR code.",
		Returns: "Active pairing code and deep-link URI.",
	}, h.issuePairingCode)
}

type deviceHandlers struct {
	service *identity.Service
	logger  *zap.SugaredLogger
}

type listDevicesRequest struct {
	Filter string `query:"filter" enum:"all,mobile,web,api" doc:"Filter by client kind."`
}

func (h deviceHandlers) list(ctx context.Context, _ *listDevicesRequest) (*rest.Response[DeviceList], error) {
	// Huma would read a filter without a value as the text "true".
	filter := strings.ToLower(strings.TrimSpace(rest.HTTPRequest(ctx).URL.Query().Get("filter")))
	switch filter {
	case "", "all", identity.DeviceKindMobile, identity.DeviceKindWeb, identity.DeviceKindAPI:
	default:
		return nil, rest.Invalid(rest.FieldErrors{"filter": "invalid"})
	}
	principal := middleware.PrincipalFrom(ctx)
	devices, err := h.service.ListDevices(ctx, principal.User.ID)
	if err != nil {
		if h.logger != nil {
			h.logger.Errorw("list devices", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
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
	return rest.Respond(DeviceList{Devices: out}), nil
}

type renameDeviceRequest struct {
	DevicePath
	Body RenameDeviceInput
}

func (h deviceHandlers) rename(ctx context.Context, in *renameDeviceRequest) (*rest.Response[Device], error) {
	deviceID, err := uuid.Parse(in.DeviceID)
	if err != nil {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	input := in.Body
	principal := middleware.PrincipalFrom(ctx)
	if err := h.service.RenameDevice(ctx, principal.User.ID, deviceID, input.Name); err != nil {
		return nil, identityError(err, "")
	}
	devices, err := h.service.ListDevices(ctx, principal.User.ID)
	if err != nil {
		if h.logger != nil {
			h.logger.Errorw("reload renamed device", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	now := time.Now().UTC()
	for _, dev := range devices {
		if dev.ID == deviceID {
			return rest.Respond(buildDeviceView(dev, principal.Session, now)), nil
		}
	}
	return nil, rest.NewProblem(http.StatusNotFound, "not_found")
}

func (h deviceHandlers) unpair(ctx context.Context, in *DevicePath) (*rest.NoContent, error) {
	deviceID, err := uuid.Parse(in.DeviceID)
	if err != nil {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	principal := middleware.PrincipalFrom(ctx)
	if err := h.service.UnpairDevice(ctx, principal.User.ID, deviceID); err != nil {
		if errors.Is(err, identity.ErrMissing) {
			return nil, rest.NewProblem(http.StatusNotFound, "not_found")
		}
		if h.logger != nil {
			h.logger.Errorw("unpair device", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	return nil, nil
}

func (h deviceHandlers) issuePairingCode(ctx context.Context, in *rest.BodyInput[*PairingCodeInput]) (*rest.Response[PairingCodeResponse], error) {
	rotate := in.Body != nil && in.Body.Rotate != nil && *in.Body.Rotate
	principal := middleware.PrincipalFrom(ctx)
	issued, err := h.service.IssuePairingCode(principal, rotate)
	if err != nil {
		return nil, identityError(err, "")
	}
	serverURL := requestOriginURL(rest.HTTPRequest(ctx))
	pairURI := fmt.Sprintf("mobius://pair?url=%s&code=%s", url.QueryEscape(serverURL), url.QueryEscape(issued.Code))
	return rest.Respond(PairingCodeResponse{
		Code:      issued.Code,
		ExpiresAt: issued.ExpiresAt.UTC(),
		ServerUrl: serverURL,
		PairUri:   pairURI,
	}), nil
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

type DevicePath struct {
	DeviceID string `path:"deviceId" format:"uuid" doc:"UUID of the connected device session."`
}

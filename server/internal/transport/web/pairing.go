package web

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	qrcode "github.com/skip2/go-qrcode"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/server/internal/transport/web/templates/components"
	"go.uber.org/zap"
)

type pairingAdmin struct {
	identity *identity.Service
	logger   *zap.SugaredLogger
}

func (p pairingAdmin) routes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.With(limit).Post("/pairing/refresh", p.refresh)
}

// Only pages that render PairDevice need to issue a code.
func (p pairingAdmin) withPairing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := components.WithPairing(r.Context(), func(ctx context.Context) *components.Pairing {
			principal, ok := middleware.Optional(r.WithContext(ctx))
			if !ok {
				return nil
			}
			view, err := p.buildView(r, principal, false)
			if err != nil {
				if p.logger != nil {
					p.logger.Warnw("build pairing QR", "error", err)
				}
				return nil
			}
			return view
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (p pairingAdmin) refresh(w http.ResponseWriter, r *http.Request) {
	principal := middleware.Principal(r)
	view, err := p.buildView(r, principal, true)
	if err != nil {
		if p.logger != nil {
			p.logger.Warnw("refresh pairing QR", "error", err)
		}
		Error(w, r, http.StatusInternalServerError)
		return
	}
	page, destination := "dashboard", "/web/"
	if r.PostFormValue("page") == "devices" {
		page, destination = "devices", devicesPath
	}
	if isHTMX(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = components.PairingCard(*view, page).Render(r.Context(), w)
		return
	}
	redirectAdmin(w, r, destination)
}

func (p pairingAdmin) buildView(r *http.Request, principal identity.Principal, rotate bool) (*components.Pairing, error) {
	issued, err := p.identity.IssuePairingCode(principal, rotate)
	if err != nil {
		return nil, err
	}
	serverURL := pairingServerURL(r)
	payload := fmt.Sprintf("mobius://pair?url=%s&code=%s", url.QueryEscape(serverURL), url.QueryEscape(issued.Code))
	svg, err := renderQRSVG(payload)
	if err != nil {
		return nil, err
	}
	return &components.Pairing{
		Code:      issued.Code,
		ServerURL: serverURL,
		QRSVG:     svg,
		ExpiresIn: max(0, int(time.Until(issued.ExpiresAt)/time.Second)),
	}, nil
}

func pairingServerURL(r *http.Request) string {
	scheme := "http"
	if middleware.Secure(r) {
		scheme = "https"
	}
	return scheme + "://" + resolvePairingHost(r.Host)
}

// resolvePairingHost replaces loopback hosts (localhost / 127.0.0.1 / ::1)
// with the machine's LAN IPv4 address so a phone on the same network can
// reach the server directly when scanning the QR code.
func resolvePairingHost(reqHost string) string {
	host, port, err := net.SplitHostPort(reqHost)
	if err != nil {
		host = reqHost
		port = ""
	}
	if !isLoopbackHost(host) {
		return reqHost
	}
	lanIP := detectLANIPv4()
	if lanIP == "" {
		return reqHost
	}
	if port != "" {
		return net.JoinHostPort(lanIP, port)
	}
	return lanIP
}

func isLoopbackHost(host string) bool {
	trimmed := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if trimmed == "localhost" || strings.HasSuffix(trimmed, ".localhost") {
		return true
	}
	ip := net.ParseIP(trimmed)
	return ip != nil && ip.IsLoopback()
}

func detectLANIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if ip4 := ip.To4(); ip4 != nil {
				return ip4.String()
			}
		}
	}
	return ""
}

// renderQRSVG encodes payload into a crisp, self-contained inline SVG path
// that complies with strict Content-Security-Policy (no img-src or data URLs).
func renderQRSVG(payload string) (string, error) {
	qr, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return "", err
	}
	qr.DisableBorder = true
	bitmap := qr.Bitmap()
	size := len(bitmap)
	if size == 0 {
		return "", fmt.Errorf("empty QR bitmap")
	}

	var path strings.Builder
	for y, row := range bitmap {
		for x, dark := range row {
			if !dark {
				continue
			}
			fmt.Fprintf(&path, "M%d %dh1v1h-1z", x, y)
		}
	}

	return fmt.Sprintf(
		`<svg class="admin-pair-qr-svg" viewBox="0 0 %d %d" role="img" aria-label="QR code to pair Mobius mobile app" shape-rendering="crispEdges"><path d="%s" fill="currentColor"/></svg>`,
		size,
		size,
		path.String(),
	), nil
}

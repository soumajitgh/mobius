package web

import (
	"strings"
	"testing"
)

func TestRenderQRSVG(t *testing.T) {
	svg, err := renderQRSVG("mobius://pair?url=http%3A%2F%2F192.168.1.10%3A8080&code=ABCD-EFGH")
	if err != nil {
		t.Fatalf("renderQRSVG: %v", err)
	}
	if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
		t.Fatalf("expected valid svg wrapper, got %q", svg[:min(len(svg), 60)])
	}
	if !strings.Contains(svg, `shape-rendering="crispEdges"`) || !strings.Contains(svg, "<path d=") {
		t.Fatal("expected crispEdges SVG path")
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for _, host := range []string{"localhost", "LOCALHOST", "127.0.0.1", "::1", "[::1]", "app.localhost"} {
		if !isLoopbackHost(host) {
			t.Errorf("expected %q to be loopback", host)
		}
	}
	for _, host := range []string{"192.168.1.20", "mobius.example.com", "10.0.0.5"} {
		if isLoopbackHost(host) {
			t.Errorf("expected %q not to be loopback", host)
		}
	}
}

func TestResolvePairingHostPreservesPublicHost(t *testing.T) {
	got := resolvePairingHost("mobius.example.com:8443")
	if got != "mobius.example.com:8443" {
		t.Fatalf("expected public host unchanged, got %q", got)
	}
}

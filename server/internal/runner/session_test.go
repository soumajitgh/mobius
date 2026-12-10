package runner

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

func TestReadRequest(t *testing.T) {
	line := `{"session":"k3x9q2m7tz1a","model":"anthropic/m","config":{"a":1}}` + "\n"
	var req protocol.StartRequest
	err := readRequest(bufio.NewReader(strings.NewReader(line+"trailing input stays unread")), &req)
	if err != nil || req.Model != "anthropic/m" || string(req.Config) != `{"a":1}` {
		t.Fatalf("readRequest() = %+v, %v", req, err)
	}
	huge := `{"model":"` + strings.Repeat("x", protocol.MaxRequestBytes) + `"}` + "\n"
	if err := readRequest(bufio.NewReaderSize(strings.NewReader(huge), 4096), &req); err == nil {
		t.Fatal("readRequest accepted an oversized request")
	}
	if err := readRequest(bufio.NewReader(strings.NewReader("")), &req); err == nil {
		t.Fatal("readRequest accepted empty input")
	}
}

func TestPathsForRejectsNonCanonicalIDs(t *testing.T) {
	for _, id := range []string{"", "../x", "K3X9Q2M7TZ1A", "k3x9q2m7tz1", "6f1c7a52-6a55-4d8e-9a39-1ea1d7d6f4b8"} {
		if _, err := pathsFor(id); err == nil {
			t.Errorf("pathsFor(%q) succeeded", id)
		}
	}
	p, err := pathsFor("k3x9q2m7tz1a")
	if err != nil || p.Workspace != "/workspace" || p.home() != "/var/lib/mobius-session/home" {
		t.Fatalf("pathsFor() = %+v, %v", p, err)
	}
}

func TestRefusePermission(t *testing.T) {
	got, _ := json.Marshal(refusePermission(json.RawMessage(`{"options":[{"optionId":"a","kind":"allow_once"},{"optionId":"r","kind":"reject_once"}]}`)))
	if string(got) != `{"outcome":{"optionId":"r","outcome":"selected"}}` {
		t.Fatalf("refusePermission() = %s", got)
	}
	got, _ = json.Marshal(refusePermission(json.RawMessage(`{"options":[{"optionId":"a","kind":"allow_once"}]}`)))
	if string(got) != `{"outcome":{"outcome":"cancelled"}}` {
		t.Fatalf("refusePermission() without a reject option = %s", got)
	}
}

package runner

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

func TestReadRequest(t *testing.T) {
	line := `{"session":"6f1c7a52-6a55-4d8e-9a39-1ea1d7d6f4b8","model":"anthropic/m","config":{"a":1}}` + "\n"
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
	for _, id := range []string{"", "../x", "6F1C7A52-6A55-4D8E-9A39-1EA1D7D6F4B8", "00000000-0000-0000-0000-000000000000"} {
		if _, err := pathsFor(id); err == nil {
			t.Errorf("pathsFor(%q) succeeded", id)
		}
	}
	p, err := pathsFor("6f1c7a52-6a55-4d8e-9a39-1ea1d7d6f4b8")
	if err != nil || p.Worktree != "/workspace/worktrees/6f1c7a52-6a55-4d8e-9a39-1ea1d7d6f4b8" || p.home() != "/workspace/sessions/6f1c7a52-6a55-4d8e-9a39-1ea1d7d6f4b8/home" {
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

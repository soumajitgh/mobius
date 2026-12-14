package runner

import (
	"bufio"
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

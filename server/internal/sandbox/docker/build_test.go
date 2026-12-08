package docker

import (
	"bytes"
	"strings"
	"testing"
)

func TestScanFileAcrossReadBoundary(t *testing.T) {
	const marker = "ephemeral-api-token"
	for _, tc := range []struct {
		suffix string
		reject bool
	}{{marker, true}, {marker[:4], false}, {"", false}} {
		input := strings.Repeat("x", 32764) + tc.suffix
		var copied bytes.Buffer
		err := scanFile(strings.NewReader(input), &copied, []string{marker}, make([]byte, 32768), len(marker)-1)
		if (err != nil) != tc.reject {
			t.Fatalf("credential detection=%t, want %t", err != nil, tc.reject)
		}
		if !tc.reject && copied.String() != input {
			t.Fatal("checksum input changed at scan boundary")
		}
	}
}

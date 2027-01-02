package session

import (
	"testing"
)

func TestNormalizeReferences(t *testing.T) {
	refs, err := normalizeReferences([]FileReference{
		{Path: "./server/main.go", Kind: ""},
		{Path: "server/main.go", Kind: "file"},
		{Path: "mobile/src/", Kind: "directory"},
	})
	if err != nil {
		t.Fatalf("normalizeReferences() error = %v", err)
	}
	if len(refs) != 2 {
		t.Fatalf("len(refs) = %d, want 2: %+v", len(refs), refs)
	}
	if refs[0] != (FileReference{Path: "server/main.go", Kind: "file"}) {
		t.Fatalf("refs[0] = %+v", refs[0])
	}
	if refs[1] != (FileReference{Path: "mobile/src", Kind: "directory"}) {
		t.Fatalf("refs[1] = %+v", refs[1])
	}
	for _, bad := range []FileReference{
		{Path: "../secret", Kind: "file"},
		{Path: "/etc/passwd", Kind: "file"},
		{Path: "ok.go", Kind: "symlink"},
	} {
		if _, err := normalizeReferences([]FileReference{bad}); err == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}
}

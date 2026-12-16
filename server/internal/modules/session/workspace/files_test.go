package workspace

import (
	"testing"
)

func TestParseWorkspaceFiles(t *testing.T) {
	raw := `===STATUS===
 M server/main.go
A  mobile/new.ts
?? docs/notes.md
R  old.txt -> renamed.txt
===RECENT===
server/main.go
README.md
server/main.go
===FILES===
1700000100	512	./server/main.go
1700000200	128	mobile/new.ts
1700000300	64	docs/notes.md
1700000050	2048	README.md
1700000010	10	renamed.txt
1700000001	9	.git/config
1700000002	9	../escape.txt
`
	res := ParseFiles(raw, false)
	if res.Truncated {
		t.Fatal("expected Truncated = false")
	}
	if len(res.Files) != 5 {
		t.Fatalf("len(Files) = %d, want 5: %+v", len(res.Files), res.Files)
	}
	byPath := map[string]WorkspaceFile{}
	for _, f := range res.Files {
		byPath[f.Path] = f
	}
	if f := byPath["server/main.go"]; f.GitStatus != "modified" || f.RecentRank != 1 || f.Size != 512 || f.ModifiedAt.Unix() != 1700000100 {
		t.Fatalf("server/main.go = %+v", f)
	}
	if f := byPath["mobile/new.ts"]; f.GitStatus != "added" || f.RecentRank != 0 {
		t.Fatalf("mobile/new.ts = %+v", f)
	}
	if f := byPath["docs/notes.md"]; f.GitStatus != "untracked" {
		t.Fatalf("docs/notes.md = %+v", f)
	}
	if f := byPath["renamed.txt"]; f.GitStatus != "renamed" {
		t.Fatalf("renamed.txt = %+v", f)
	}
	if f := byPath["README.md"]; f.RecentRank != 2 || f.GitStatus != "" {
		t.Fatalf("README.md = %+v", f)
	}
}

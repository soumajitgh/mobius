package gitdiff

import (
	"reflect"
	"strings"
	"testing"
)

const sample = `diff --git a/main.go b/main.go
index 1111111..2222222 100644
--- a/main.go
+++ b/main.go
@@ -1,4 +1,5 @@ package main
 package main
-
-func old() {}
+
+// New says hi.
+func New() {}

diff --git a/docs/new file.md b/docs/new file.md
new file mode 100644
index 0000000..3333333
--- /dev/null
+++ b/docs/new file.md
@@ -0,0 +1 @@
+hello
\ No newline at end of file
diff --git a/gone.txt b/gone.txt
deleted file mode 100644
index 4444444..0000000
--- a/gone.txt
+++ /dev/null
@@ -1,2 +0,0 @@
-a
-b
diff --git a/old/name.go b/new/name.go
similarity index 100%
rename from old/name.go
rename to new/name.go
diff --git a/logo.png b/logo.png
new file mode 100644
index 0000000..5555555
Binary files /dev/null and b/logo.png differ
diff --git a/run.sh b/run.sh
old mode 100644
new mode 100755
diff --git "a/caf\303\251.txt" "b/caf\303\251.txt"
index 6666666..7777777 100644
--- "a/caf\303\251.txt"
+++ "b/caf\303\251.txt"
@@ -1 +1 @@
-old
+new
`

func TestParse(t *testing.T) {
	files := Parse(sample, 0)
	type summary struct {
		Old, New   string
		Status     Status
		Binary     bool
		Mode       string
		Add, Del   int
		Hunks      int
		Fingerprnt bool
	}
	var got []summary
	for _, f := range files {
		got = append(got, summary{f.OldPath, f.NewPath, f.Status, f.Binary, f.ModeChange, f.Additions, f.Deletions, len(f.Hunks), f.Fingerprint != ""})
	}
	want := []summary{
		{"main.go", "main.go", Modified, false, "", 3, 2, 1, true},
		{"", "docs/new file.md", Added, false, "", 1, 0, 1, true},
		{"gone.txt", "", Deleted, false, "", 0, 2, 1, true},
		{"old/name.go", "new/name.go", Renamed, false, "", 0, 0, 0, true},
		{"", "logo.png", Added, true, "", 0, 0, 0, true},
		{"run.sh", "run.sh", Modified, false, "100644 → 100755", 0, 0, 0, true},
		{"café.txt", "café.txt", Modified, false, "", 1, 1, 1, true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("files:\n got %+v\nwant %+v", got, want)
	}

	h := files[0].Hunks[0]
	if h.Section != "package main" || h.Header() != "@@ -1,4 +1,5 @@" {
		t.Fatalf("hunk = %q %q", h.Section, h.Header())
	}
	type numbered struct {
		Op       Op
		Old, New int
		Text     string
	}
	var lines []numbered
	for _, l := range h.Lines {
		lines = append(lines, numbered{l.Op, l.Old, l.New, l.Text})
	}
	wantLines := []numbered{
		{Context, 1, 1, "package main"},
		{Remove, 2, 0, ""},
		{Remove, 3, 0, "func old() {}"},
		{Add, 0, 2, ""},
		{Add, 0, 3, "// New says hi."},
		{Add, 0, 4, "func New() {}"},
		{Context, 4, 5, ""},
	}
	if !reflect.DeepEqual(lines, wantLines) {
		t.Fatalf("lines:\n got %+v\nwant %+v", lines, wantLines)
	}
	if added := files[1].Hunks[0].Lines[0]; !added.NoNewline || added.New != 1 {
		t.Fatalf("added line = %+v", added)
	}
	if files[2].Path() != "gone.txt" || files[1].Path() != "docs/new file.md" {
		t.Fatalf("paths = %q %q", files[2].Path(), files[1].Path())
	}
}

func TestParseBoundsLines(t *testing.T) {
	var b strings.Builder
	b.WriteString("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -0,0 +1,5 @@\n")
	for range 5 {
		b.WriteString("+line\n")
	}
	b.WriteString("diff --git a/y b/y\n--- a/y\n+++ b/y\n@@ -1 +1 @@\n-a\n+b\n")
	files := Parse(b.String(), 3)
	if len(files) != 2 {
		t.Fatalf("files = %d", len(files))
	}
	if x := files[0]; !x.Truncated || x.Lines() != 3 || x.Additions != 5 {
		t.Fatalf("x = truncated %v, %d lines, +%d", x.Truncated, x.Lines(), x.Additions)
	}
	if y := files[1]; y.Truncated || y.Lines() != 2 {
		t.Fatalf("y = truncated %v, %d lines", y.Truncated, y.Lines())
	}
}

func TestParseCutShort(t *testing.T) {
	// A diff cut mid-hunk keeps the lines it has.
	files := Parse("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n-b\n+c", 0)
	if len(files) != 1 || files[0].Lines() != 3 || files[0].Additions != 1 {
		t.Fatalf("files = %+v", files)
	}
}

func TestFingerprintChangesWithContent(t *testing.T) {
	a := Parse("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n", 0)[0]
	b := Parse("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+c\n", 0)[0]
	if a.Fingerprint == b.Fingerprint {
		t.Fatal("different changes share a fingerprint")
	}
}

func TestHeaderPaths(t *testing.T) {
	for _, tc := range []struct{ in, a, b string }{
		{"a/x b/x", "x", "x"},
		{"a/with space b/with space", "with space", "with space"},
		{`"a/t\tab" "b/t\tab"`, "t\tab", "t\tab"},
	} {
		a, b, ok := headerPaths(tc.in)
		if !ok || a != tc.a || b != tc.b {
			t.Errorf("headerPaths(%q) = %q %q %v", tc.in, a, b, ok)
		}
	}
}

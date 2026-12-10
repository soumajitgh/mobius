// Package gitdiff reads the unified diffs `git diff` prints into files, hunks
// and numbered lines. It expects Git's own output with the a/ and b/
// prefixes, without colour or external diff drivers.
package gitdiff

import (
	"hash"
	"hash/fnv"
	"strconv"
	"strings"
)

// Status says what a change did to a file.
type Status string

const (
	Added    Status = "added"
	Deleted  Status = "deleted"
	Modified Status = "modified"
	Renamed  Status = "renamed"
	Copied   Status = "copied"
)

// Op is what a diff line does.
type Op string

const (
	Context Op = "context"
	Add     Op = "add"
	Remove  Op = "remove"
)

// File is one file's change.
type File struct {
	// OldPath is empty for an added file and NewPath for a deleted one.
	OldPath string
	NewPath string
	Status  Status
	// Binary files have no hunks.
	Binary bool
	// ModeChange describes a changed file mode, such as "100644 → 100755".
	ModeChange string
	Hunks      []Hunk
	Additions  int
	Deletions  int
	// Truncated reports hunks left out to keep the file short.
	Truncated bool
	// Fingerprint identifies this version of the change, so a reader can
	// tell when a file they reviewed changed again.
	Fingerprint string
}

// Path is the file's current path, or its last one when it was deleted.
func (f File) Path() string {
	if f.NewPath != "" {
		return f.NewPath
	}
	return f.OldPath
}

// Lines counts the lines the file's hunks show.
func (f File) Lines() int {
	n := 0
	for _, h := range f.Hunks {
		n += len(h.Lines)
	}
	return n
}

// Hunk is a run of changed lines with their context.
type Hunk struct {
	OldStart, OldLines int
	NewStart, NewLines int
	// Section is the enclosing function or heading Git found, if any.
	Section string
	Lines   []Line
}

// Header is the hunk's range line, as in "@@ -1,4 +1,5 @@".
func (h Hunk) Header() string {
	return "@@ -" + span(h.OldStart, h.OldLines) + " +" + span(h.NewStart, h.NewLines) + " @@"
}

func span(start, lines int) string {
	if lines == 1 {
		return strconv.Itoa(start)
	}
	return strconv.Itoa(start) + "," + strconv.Itoa(lines)
}

// Line is one line of a hunk. Old and New are its line numbers on each side;
// zero where the line does not exist.
type Line struct {
	Op   Op
	Text string
	Old  int
	New  int
	// NoNewline marks a last line without a newline at its end.
	NoNewline bool
}

// Parse reads diff text. maxLines bounds the lines each file keeps; zero
// means no bound. A diff cut short ends with its last complete line.
func Parse(diff string, maxLines int) []File {
	p := parser{maxLines: maxLines}
	for len(diff) > 0 {
		line, rest, _ := strings.Cut(diff, "\n")
		diff = rest
		p.line(line)
	}
	p.finish()
	return p.files
}

type parser struct {
	maxLines int
	files    []File
	cur      *File
	hash     hash.Hash64
	// kept counts the lines the current file keeps.
	kept int
	// hunk is the open hunk, and old and new the lines it still expects;
	// oldNo and newNo number its next line.
	hunk         *Hunk
	old, new     int
	oldNo, newNo int
	oldMode      string
}

func (p *parser) line(l string) {
	if p.hunk != nil && (p.old > 0 || p.new > 0 || strings.HasPrefix(l, `\`)) && p.hunkLine(l) {
		p.write(l)
		return
	}
	p.hunk = nil
	switch {
	case strings.HasPrefix(l, "diff --git "):
		p.start(l)
	case p.cur == nil:
		// Text before the first file is not part of a change.
	case strings.HasPrefix(l, "@@ "):
		p.startHunk(l)
	case strings.HasPrefix(l, "--- "):
		if path, ok := diffPath(l[4:], "a/"); ok {
			p.cur.OldPath = path
		} else {
			p.cur.OldPath = ""
		}
	case strings.HasPrefix(l, "+++ "):
		if path, ok := diffPath(l[4:], "b/"); ok {
			p.cur.NewPath = path
		} else {
			p.cur.NewPath = ""
		}
	case strings.HasPrefix(l, "new file mode "):
		p.cur.Status, p.cur.OldPath = Added, ""
	case strings.HasPrefix(l, "deleted file mode "):
		p.cur.Status, p.cur.NewPath = Deleted, ""
	case strings.HasPrefix(l, "rename from "):
		p.cur.Status, p.cur.OldPath = Renamed, unquote(l[len("rename from "):])
	case strings.HasPrefix(l, "rename to "):
		p.cur.Status, p.cur.NewPath = Renamed, unquote(l[len("rename to "):])
	case strings.HasPrefix(l, "copy from "):
		p.cur.Status, p.cur.OldPath = Copied, unquote(l[len("copy from "):])
	case strings.HasPrefix(l, "copy to "):
		p.cur.Status, p.cur.NewPath = Copied, unquote(l[len("copy to "):])
	case strings.HasPrefix(l, "old mode "):
		p.oldMode = l[len("old mode "):]
	case strings.HasPrefix(l, "new mode "):
		p.cur.ModeChange = p.oldMode + " → " + l[len("new mode "):]
	case strings.HasPrefix(l, "Binary files ") || l == "GIT binary patch":
		p.cur.Binary = true
	}
	p.write(l)
}

func (p *parser) start(l string) {
	p.finish()
	p.files = append(p.files, File{Status: Modified})
	p.cur = &p.files[len(p.files)-1]
	p.hash, p.kept, p.oldMode = fnv.New64a(), 0, ""
	if a, b, ok := headerPaths(l[len("diff --git "):]); ok {
		p.cur.OldPath, p.cur.NewPath = a, b
	}
}

func (p *parser) startHunk(l string) {
	ranges, section, ok := strings.Cut(l[3:], " @@")
	if !ok {
		return
	}
	oldR, newR, ok := strings.Cut(ranges, " ")
	if !ok || !strings.HasPrefix(oldR, "-") || !strings.HasPrefix(newR, "+") {
		return
	}
	h := Hunk{Section: strings.TrimSpace(section)}
	h.OldStart, h.OldLines = parseRange(oldR[1:])
	h.NewStart, h.NewLines = parseRange(newR[1:])
	p.cur.Hunks = append(p.cur.Hunks, h)
	p.hunk = &p.cur.Hunks[len(p.cur.Hunks)-1]
	p.old, p.new = h.OldLines, h.NewLines
	p.oldNo, p.newNo = h.OldStart, h.NewStart
}

// hunkLine adds a line to the open hunk. It returns false for a line that is
// not part of a hunk, which ends the hunk early.
func (p *parser) hunkLine(l string) bool {
	if strings.HasPrefix(l, `\`) {
		if n := len(p.hunk.Lines); n > 0 {
			p.hunk.Lines[n-1].NoNewline = true
		}
		return true
	}
	var op Op
	text := l
	if l != "" {
		text = l[1:]
	}
	switch {
	case l == "" || l[0] == ' ':
		op = Context
		p.old--
		p.new--
	case l[0] == '-':
		op = Remove
		p.old--
		p.cur.Deletions++
	case l[0] == '+':
		op = Add
		p.new--
		p.cur.Additions++
	default:
		p.old, p.new = 0, 0
		return false
	}
	line := Line{Op: op, Text: text}
	if op != Add {
		line.Old = p.oldNo
		p.oldNo++
	}
	if op != Remove {
		line.New = p.newNo
		p.newNo++
	}
	if p.maxLines > 0 && p.kept >= p.maxLines {
		p.cur.Truncated = true
		return true
	}
	p.kept++
	p.hunk.Lines = append(p.hunk.Lines, line)
	return true
}

func (p *parser) write(l string) {
	if p.hash != nil {
		_, _ = p.hash.Write([]byte(l))
		_, _ = p.hash.Write([]byte{'\n'})
	}
}

func (p *parser) finish() {
	if p.cur == nil {
		return
	}
	// Hunks left empty by the line bound are dropped.
	hunks := p.cur.Hunks[:0]
	for _, h := range p.cur.Hunks {
		if len(h.Lines) > 0 {
			hunks = append(hunks, h)
		}
	}
	p.cur.Hunks = hunks
	p.cur.Fingerprint = strconv.FormatUint(p.hash.Sum64(), 36)
	p.cur, p.hunk, p.hash = nil, nil, nil
}

func parseRange(s string) (start, lines int) {
	a, b, ok := strings.Cut(s, ",")
	start, _ = strconv.Atoi(a)
	if !ok {
		return start, 1
	}
	lines, _ = strconv.Atoi(b)
	return start, lines
}

// diffPath reads a ---/+++ path: false for /dev/null.
func diffPath(s, prefix string) (string, bool) {
	s = unquote(strings.TrimSuffix(s, "\t"))
	if s == "/dev/null" {
		return "", false
	}
	return strings.TrimPrefix(s, prefix), true
}

// headerPaths reads "a/<old> b/<new>" from a diff --git line. Unquoted paths
// with spaces are ambiguous there; they are read when both sides match, and
// otherwise the ---, +++ or rename lines that follow name them.
func headerPaths(s string) (string, string, bool) {
	if strings.HasPrefix(s, `"`) {
		a, rest, ok := cutQuoted(s)
		if !ok {
			return "", "", false
		}
		rest = strings.TrimPrefix(rest, " ")
		b := unquote(rest)
		return strings.TrimPrefix(a, "a/"), strings.TrimPrefix(b, "b/"), true
	}
	if !strings.HasPrefix(s, "a/") {
		return "", "", false
	}
	if i := strings.Index(s, ` "b/`); i >= 0 {
		return s[2:i], strings.TrimPrefix(unquote(s[i+1:]), "b/"), true
	}
	// Both halves are equal for an unrenamed file: "a/x b/x".
	if n := len(s); n%2 == 1 {
		a, b := s[:n/2], s[n/2+1:]
		if s[n/2] == ' ' && strings.HasPrefix(b, "b/") && a[2:] == b[2:] {
			return a[2:], b[2:], true
		}
	}
	return "", "", false
}

// cutQuoted reads a leading C-quoted string and returns it unquoted with the
// text after it.
func cutQuoted(s string) (string, string, bool) {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return unquote(s[:i+1]), s[i+1:], true
		}
	}
	return "", "", false
}

// unquote undoes Git's C-style quoting of unusual paths; plain paths pass
// through. Git escapes bytes as octal, which strconv reads too.
func unquote(s string) string {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return s[1 : len(s)-1]
}

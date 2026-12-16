package web

import (
	"fmt"
	"strings"

	sessionsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/sessions"
)

const (
	// diffCells bounds the line-matching table; larger edits show the old
	// and new text whole instead of the changed lines.
	diffCells = 250_000
	// diffContext is how many unchanged lines surround each change.
	diffContext = 3
	// maxDiffLines bounds the lines one diff shows.
	maxDiffLines = 400
)

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// diffLines returns the changed lines of an edit with a little context, and
// whether it left lines out to stay short.
func diffLines(oldText, newText string) ([]sessionsview.DiffLine, bool) {
	a, b := splitLines(oldText), splitLines(newText)
	var lines []sessionsview.DiffLine
	if len(a)*len(b) > diffCells {
		for _, l := range a {
			lines = append(lines, sessionsview.DiffLine{Op: sessionsview.DiffRemove, Text: l})
		}
		for _, l := range b {
			lines = append(lines, sessionsview.DiffLine{Op: sessionsview.DiffAdd, Text: l})
		}
		return capLines(lines)
	}

	// common[i][j] is the length of the longest common subsequence of a[i:]
	// and b[j:].
	common := make([][]int32, len(a)+1)
	for i := range common {
		common[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			lines = append(lines, sessionsview.DiffLine{Op: sessionsview.DiffContext, Text: a[i]})
			i, j = i+1, j+1
		// Removed lines come before the lines that replace them, as in Git.
		case i < len(a) && (j == len(b) || common[i+1][j] >= common[i][j+1]):
			lines = append(lines, sessionsview.DiffLine{Op: sessionsview.DiffRemove, Text: a[i]})
			i++
		default:
			lines = append(lines, sessionsview.DiffLine{Op: sessionsview.DiffAdd, Text: b[j]})
			j++
		}
	}
	return capLines(trimContext(lines))
}

// trimContext folds runs of unchanged lines far from any change.
func trimContext(lines []sessionsview.DiffLine) []sessionsview.DiffLine {
	near := make([]bool, len(lines))
	for i, l := range lines {
		if l.Op == sessionsview.DiffContext {
			continue
		}
		for k := max(0, i-diffContext); k <= min(len(lines)-1, i+diffContext); k++ {
			near[k] = true
		}
	}
	var out []sessionsview.DiffLine
	hidden := 0
	flush := func() {
		if hidden > 0 {
			out = append(out, sessionsview.DiffLine{Op: sessionsview.DiffGap, Text: fmt.Sprintf("%d unchanged lines", hidden)})
			hidden = 0
		}
	}
	for i, l := range lines {
		if l.Op == sessionsview.DiffContext && !near[i] {
			hidden++
			continue
		}
		flush()
		out = append(out, l)
	}
	if len(out) > 0 {
		flush()
	}
	return out
}

func capLines(lines []sessionsview.DiffLine) ([]sessionsview.DiffLine, bool) {
	if len(lines) <= maxDiffLines {
		return lines, false
	}
	return lines[:maxDiffLines], true
}

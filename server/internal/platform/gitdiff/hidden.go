package gitdiff

import (
	"fmt"
	"path"
)

const hiddenChangeLines = 400

var generatedFiles = map[string]bool{
	"go.sum": true, "package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true,
	"bun.lock": true, "bun.lockb": true, "Cargo.lock": true, "poetry.lock": true, "uv.lock": true,
	"Gemfile.lock": true, "composer.lock": true, "Pipfile.lock": true, "flake.lock": true,
}

// HiddenReason returns a human-readable explanation when a file's diff should
// be collapsed by default (lockfiles, large deletions, or oversized diffs).
func HiddenReason(f File) string {
	lines := f.Lines()
	name := path.Base(f.Path())
	switch {
	case lines == 0:
		return ""
	case generatedFiles[name]:
		return "Generated files are not shown by default."
	case f.Status == Deleted && lines > 50:
		return fmt.Sprintf("This file was deleted (%d lines).", f.Deletions)
	case lines > hiddenChangeLines:
		return fmt.Sprintf("Large diffs are not shown by default (%d lines).", lines)
	default:
		return ""
	}
}

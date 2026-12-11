package secretstore

import (
	"cmp"
	"slices"
	"strings"
)

const (
	// Redacted replaces any matched secret value in masked output.
	Redacted = "[REDACTED]"
	// minRedactLen prevents very short values (e.g. 1-3 chars) from corrupting
	// ordinary output when redacting.
	minRedactLen = 4
)

// Redactor masks sensitive secret values in strings and byte slices.
// A nil or empty Redactor is a no-op. Redactor is safe for concurrent use.
type Redactor struct {
	replacer *strings.Replacer
}

// NewRedactor builds a Redactor for the given secret values. Values shorter
// than 4 bytes are ignored; remaining values are deduplicated and matched
// longest-first so shorter substrings cannot interfere with longer secrets.
func NewRedactor(secrets ...string) *Redactor {
	seen := make(map[string]struct{}, len(secrets))
	unique := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if len(s) < minRedactLen {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		unique = append(unique, s)
	}
	if len(unique) == 0 {
		return &Redactor{}
	}
	// Longest-first guarantees a prefix/substring secret does not partially
	// match a longer secret.
	slices.SortFunc(unique, func(a, b string) int {
		if c := cmp.Compare(len(b), len(a)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	pairs := make([]string, 0, len(unique)*2)
	for _, s := range unique {
		pairs = append(pairs, s, Redacted)
	}
	return &Redactor{replacer: strings.NewReplacer(pairs...)}
}

// Empty reports whether the redactor has no active secret patterns.
func (r *Redactor) Empty() bool {
	return r == nil || r.replacer == nil
}

// Mask replaces every occurrence of a registered secret in s with Redacted.
func (r *Redactor) Mask(s string) string {
	if r.Empty() || s == "" {
		return s
	}
	return r.replacer.Replace(s)
}

// MaskBytes returns a byte slice with every registered secret replaced by
// Redacted. If the redactor is empty or b is empty, b is returned unchanged.
func (r *Redactor) MaskBytes(b []byte) []byte {
	if r.Empty() || len(b) == 0 {
		return b
	}
	return []byte(r.replacer.Replace(string(b)))
}

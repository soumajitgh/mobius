// Package nanoid makes the short random IDs Mobius gives its records:
// projects, sessions, sandboxes, LLM connections and profiles, and
// short-lived internal handles. Identity keeps UUIDs.
//
// An ID is 12 characters from a-z and 0-9, about 62 bits of randomness. It
// is lowercase so it is valid in Docker image names and cannot collide on a
// case-insensitive file system, and it needs no escaping in URLs, paths or
// Git branch names.
package nanoid

import "crypto/rand"

const (
	// Length is the number of characters in an ID.
	Length   = 12
	alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
)

// New returns a random ID.
func New() string {
	id := make([]byte, 0, Length)
	buf := make([]byte, Length*2)
	for len(id) < Length {
		rand.Read(buf)
		for _, b := range buf {
			// Masking to 6 bits and rejecting values past the alphabet keeps
			// every character equally likely.
			if i := int(b & 63); i < len(alphabet) && len(id) < Length {
				id = append(id, alphabet[i])
			}
		}
	}
	return string(id)
}

// Valid reports whether id has the shape New produces.
func Valid(id string) bool {
	if len(id) != Length {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

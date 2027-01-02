package session

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	// DefaultTitle is the initial name given to a newly created session until
	// the naming workflow or the user renames it.
	DefaultTitle = "New session"

	// namingTimeout bounds one session-naming LLM call.
	namingTimeout = 15 * time.Second
)

// TitleGenerator produces a short title for a session from its first user message.
type TitleGenerator interface {
	GenerateTitle(ctx context.Context, owner uuid.UUID, message string) (string, error)
}

// SanitizeTitle cleans a model-generated title into a short, valid session title.
func SanitizeTitle(raw string) string {
	raw = strings.TrimSpace(raw)
	if line, _, ok := strings.Cut(raw, "\n"); ok {
		raw = line
	}
	raw = strings.TrimSpace(raw)
	for _, prefix := range []string{"Title:", "title:", "Session:", "session:"} {
		if strings.HasPrefix(raw, prefix) {
			raw = strings.TrimSpace(strings.TrimPrefix(raw, prefix))
		}
	}
	raw = strings.Trim(raw, "\"'`*_# ")
	raw = strings.TrimRight(raw, ".,!?:;—–-")
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	title := strings.Join(strings.Fields(raw), " ")
	if title == "" || !utf8.ValidString(title) {
		return ""
	}
	if utf8.RuneCountInString(title) > MaxTitleLength {
		runes := []rune(title)
		title = strings.TrimSpace(string(runes[:MaxTitleLength]))
	}
	return title
}

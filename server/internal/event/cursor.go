package event

import (
	"net/url"
	"regexp"
	"strconv"
)

var streamIDPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var digits = regexp.MustCompile(`^[0-9]+$`)

// ParseCursor validates the shared HTTP cursor representation. A nil sequence
// starts at the oldest retained event, including after retention has advanced.
func ParseCursor(query url.Values) (string, *int64, error) {
	id := query.Get("stream_id")
	if values, ok := query["stream_id"]; ok && (len(values) != 1 || !streamIDPattern.MatchString(id)) {
		return "", nil, ErrCursor
	}
	values, ok := query["after"]
	if !ok {
		return id, nil, nil
	}
	if len(values) != 1 || !digits.MatchString(values[0]) {
		return "", nil, ErrCursor
	}
	seq, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil || seq > MaxSequence {
		return "", nil, ErrCursor
	}
	return id, &seq, nil
}

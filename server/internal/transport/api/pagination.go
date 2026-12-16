package api

import (
	"cmp"
	"encoding/base64"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
)

// maxCursor bounds the cursor parameter, as published in contract/openapi.yaml.
const maxCursor = 256

// pageKey is an item's place in a list: pinned items first, then by time,
// then by ID, so items that share a time keep a stable order.
type pageKey struct {
	pinned bool
	at     time.Time
	id     string
}

// pageOrder sorts a list. Its name is written into cursors, so a cursor
// read under another order is rejected instead of skipping items.
type pageOrder struct {
	name      string
	ascending bool
}

// compare orders a before b: pinned first, then by time and ID in the
// order's direction.
func (o pageOrder) compare(a, b pageKey) int {
	if a.pinned != b.pinned {
		if a.pinned {
			return -1
		}
		return 1
	}
	c := a.at.Compare(b.at)
	if c == 0 {
		c = cmp.Compare(a.id, b.id)
	}
	if o.ascending {
		return c
	}
	return -c
}

// encode writes the key as an opaque, URL-safe cursor.
func (o pageOrder) encode(k pageKey) string {
	pinned := "0"
	if k.pinned {
		pinned = "1"
	}
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{o.name, pinned, strconv.FormatInt(k.at.UnixNano(), 10), k.id}, ".")))
}

func (o pageOrder) decode(raw string) (pageKey, bool) {
	if len(raw) > maxCursor {
		return pageKey{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return pageKey{}, false
	}
	parts := strings.Split(string(b), ".")
	if len(parts) != 4 || parts[0] != o.name || (parts[1] != "0" && parts[1] != "1") || !nanoid.Valid(parts[3]) {
		return pageKey{}, false
	}
	n, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return pageKey{}, false
	}
	return pageKey{pinned: parts[1] == "1", at: time.Unix(0, n), id: parts[3]}, true
}

// pageRequest is a page's order, position and size.
type pageRequest struct {
	order pageOrder
	after *pageKey
	limit int
}

// readPage reads the cursor and limit query parameters for a list in the
// given order. It writes the problem and reports false when either is
// invalid: an unreadable cursor is invalid_cursor, a limit outside 1 to
// maxLimit is invalid_input.
func readPage(w http.ResponseWriter, values url.Values, order pageOrder, defaultLimit, maxLimit int) (pageRequest, bool) {
	page := pageRequest{order: order, limit: defaultLimit}
	if values.Has("limit") {
		n, err := strconv.Atoi(values.Get("limit"))
		if err != nil || len(values["limit"]) > 1 || n < 1 || n > maxLimit {
			failure(w, identity.Fields{"limit": "invalid"})
			return pageRequest{}, false
		}
		page.limit = n
	}
	if values.Has("cursor") {
		key, ok := order.decode(values.Get("cursor"))
		if !ok || len(values["cursor"]) > 1 {
			WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
			return pageRequest{}, false
		}
		page.after = &key
	}
	return page, true
}

// queryValues parses the request's query string, writing invalid_input when it
// cannot be read.
func queryValues(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		failure(w, identity.Fields{"query": "invalid"})
		return nil, false
	}
	return values, true
}

// paginate sorts items in the request's order and returns the page after its
// cursor, with the cursor of the next page or nil on the last one. The cursor
// names a position, not an offset, so items added before it do not shift the
// pages that follow.
func paginate[T any](items []T, key func(T) pageKey, page pageRequest) ([]T, *string) {
	sorted := slices.Clone(items)
	slices.SortFunc(sorted, func(a, b T) int { return page.order.compare(key(a), key(b)) })
	start := 0
	if page.after != nil {
		start, _ = slices.BinarySearchFunc(sorted, *page.after, func(item T, after pageKey) int {
			if page.order.compare(key(item), after) <= 0 {
				return -1
			}
			return 1
		})
	}
	end := min(start+page.limit, len(sorted))
	out := sorted[start:end]
	if end == len(sorted) {
		return out, nil
	}
	next := page.order.encode(key(out[len(out)-1]))
	return out, &next
}

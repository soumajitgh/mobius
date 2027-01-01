package rest

import (
	"cmp"
	"encoding/base64"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
)

// maxCursor bounds the cursor parameter, as documented in its maxLength tag.
const maxCursor = 256

// PageKey is an item's place in a list: pinned items first, then by time or
// label, then by ID, so items that share a key keep a stable order.
type PageKey struct {
	Pinned bool
	At     time.Time
	Label  string
	ID     string
}

// PageOrder sorts a list. Its name is written into cursors, so a cursor
// read under another order is rejected instead of skipping items.
type PageOrder struct {
	Name      string
	Ascending bool
	ByLabel   bool
}

func (o PageOrder) compare(a, b PageKey) int {
	if a.Pinned != b.Pinned {
		if a.Pinned {
			return -1
		}
		return 1
	}
	var c int
	if o.ByLabel {
		c = cmp.Compare(a.Label, b.Label)
	} else {
		c = a.At.Compare(b.At)
	}
	if c == 0 {
		c = cmp.Compare(a.ID, b.ID)
	}
	if o.Ascending {
		return c
	}
	return -c
}

func (o PageOrder) encode(k PageKey) string {
	pinned := "0"
	if k.Pinned {
		pinned = "1"
	}
	var mid string
	if o.ByLabel {
		label := k.Label
		if len(label) > 64 {
			label = label[:64]
		}
		mid = base64.RawURLEncoding.EncodeToString([]byte(label))
	} else {
		mid = strconv.FormatInt(k.At.UnixNano(), 10)
	}
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{o.Name, pinned, mid, k.ID}, ".")))
}

func (o PageOrder) decode(raw string) (PageKey, bool) {
	if len(raw) > maxCursor {
		return PageKey{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return PageKey{}, false
	}
	parts := strings.Split(string(b), ".")
	if len(parts) != 4 || parts[0] != o.Name || (parts[1] != "0" && parts[1] != "1") || !nanoid.Valid(parts[3]) {
		return PageKey{}, false
	}
	if o.ByLabel {
		label, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil {
			return PageKey{}, false
		}
		return PageKey{Pinned: parts[1] == "1", Label: string(label), ID: parts[3]}, true
	}
	n, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return PageKey{}, false
	}
	return PageKey{Pinned: parts[1] == "1", At: time.Unix(0, n), ID: parts[3]}, true
}

type pageRequest struct {
	order PageOrder
	after *PageKey
	limit int
}

// ReadPage reads the cursor and limit query parameters for a list in the
// given order.
func ReadPage(order PageOrder, cursor string, limit int) (pageRequest, error) {
	page := pageRequest{order: order, limit: limit}
	if cursor != "" {
		key, ok := order.decode(cursor)
		if !ok {
			return pageRequest{}, NewProblem(http.StatusBadRequest, "invalid_cursor")
		}
		page.after = &key
	}
	return page, nil
}

// Paginate sorts items in the request's order and returns the page after its
// cursor, with the cursor of the next page or nil on the last one.
func Paginate[T any](items []T, key func(T) PageKey, page pageRequest) ([]T, *string) {
	sorted := slices.Clone(items)
	slices.SortFunc(sorted, func(a, b T) int { return page.order.compare(key(a), key(b)) })
	start := 0
	if page.after != nil {
		start, _ = slices.BinarySearchFunc(sorted, *page.after, func(item T, after PageKey) int {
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

package nanoid_test

import (
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
)

func TestNew(t *testing.T) {
	seen := map[string]bool{}
	counts := map[rune]int{}
	for range 5000 {
		id := nanoid.New()
		if !nanoid.Valid(id) {
			t.Fatalf("New returned invalid ID %q", id)
		}
		if seen[id] {
			t.Fatalf("New repeated %q", id)
		}
		seen[id] = true
		for _, c := range id {
			counts[c]++
		}
	}
	// 60000 characters over 36 symbols is about 1667 each.
	if len(counts) != 36 {
		t.Fatalf("New used %d symbols, want 36", len(counts))
	}
	for c, n := range counts {
		if n < 1300 || n > 2050 {
			t.Fatalf("symbol %q appeared %d times", c, n)
		}
	}
}

func TestValid(t *testing.T) {
	for _, id := range []string{"k3x9q2m7tz1a", "000000000000", "zzzzzzzzzzzz"} {
		if !nanoid.Valid(id) {
			t.Errorf("Valid(%q) = false", id)
		}
	}
	for _, id := range []string{"", "k3x9q2m7tz1", "k3x9q2m7tz1ab", "K3X9Q2M7TZ1A", "k3x9q2m7tz1-", "../../etc/pa", "123e4567-e89b-12d3-a456-426614174000", strings.Repeat("a", 36)} {
		if nanoid.Valid(id) {
			t.Errorf("Valid(%q) = true", id)
		}
	}
}

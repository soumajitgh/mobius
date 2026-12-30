package secretstore_test

import (
	"bytes"
	"sync"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
)

func TestRedactorLongestMatchAndBoundaries(t *testing.T) {
	var nilRedactor *secretstore.Redactor
	if !nilRedactor.Empty() || nilRedactor.Mask("hello") != "hello" {
		t.Fatal("nil redactor must be a no-op")
	}

	// Short secrets (< 4 chars) are ignored so ordinary words aren't corrupted.
	empty := secretstore.NewRedactor("", "a", "ab", "abc")
	if !empty.Empty() || empty.Mask("abc def") != "abc def" {
		t.Fatalf("short secrets should not activate redactor: %q", empty.Mask("abc def"))
	}

	// Overlapping secrets: longer secret must be matched completely instead of
	// leaving trailing characters behind.
	r := secretstore.NewRedactor("ghp_1234", "ghp_1234567890", "ghp_1234567890")
	in := "Authorization: Bearer ghp_1234567890 and short ghp_1234"
	want := "Authorization: Bearer [REDACTED] and short [REDACTED]"
	if got := r.Mask(in); got != want {
		t.Fatalf("Mask() = %q, want %q", got, want)
	}
	if got := r.MaskBytes([]byte(in)); !bytes.Equal(got, []byte(want)) {
		t.Fatalf("MaskBytes() = %q, want %q", got, want)
	}
}

func TestRedactorConcurrentUse(t *testing.T) {
	r := secretstore.NewRedactor("secret_one_1111", "secret_two_2222")
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				got := r.Mask("a=secret_one_1111 b=secret_two_2222")
				if got != "a=[REDACTED] b=[REDACTED]" {
					t.Errorf("unexpected masked output: %q", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}

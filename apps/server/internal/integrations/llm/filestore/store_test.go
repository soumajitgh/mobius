package filestore

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

func testStore(t *testing.T, path string, secret []byte) *Store {
	t.Helper()
	s, err := New(path, secret)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFileStoreOwnerIsolationAndRekey(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "credentials", "providers.json")
	oldKey, newKey := bytes.Repeat([]byte{42}, 32), bytes.Repeat([]byte{85}, 32)
	owner, other := uuid.New(), uuid.New()
	first := testStore(t, path, oldKey)
	c := llm.Connection{Metadata: llm.ConnectionMetadata{ID: "personal", Provider: "openai", AuthType: llm.AuthAPIKey}, APIKey: "example-key-one"}
	if err := first.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty store created a data file: %v", err)
	}
	if err := first.SaveConnection(ctx, owner, c); err != nil {
		t.Fatal(err)
	}
	reopened := testStore(t, path, oldKey)
	if got, err := reopened.GetConnection(ctx, owner, c.Metadata.ID); err != nil || got != c {
		t.Fatal("connection did not survive reopening", err)
	}
	if _, err := reopened.GetConnection(ctx, other, c.Metadata.ID); !errors.Is(err, llm.ErrNotFound) {
		t.Fatal("another owner could read the connection", err)
	}
	if err := reopened.DeleteConnection(ctx, other, c.Metadata.ID); !errors.Is(err, llm.ErrNotFound) {
		t.Fatal("another owner could delete the connection", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(before, []byte(c.APIKey)) || bytes.Contains(before, []byte(owner.String())) ||
		bytes.Contains(before, []byte(c.Metadata.ID)) {
		t.Fatal("credential or connection metadata appears in plaintext")
	}
	for path, want := range map[string]os.FileMode{path: 0o600, path + ".lock": 0o600, filepath.Dir(path): 0o700} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("unexpected permissions on %s: %v", path, err)
		}
	}
	wrong := testStore(t, path, newKey)
	if err := wrong.SaveConnection(ctx, owner, c); !errors.Is(err, ErrUnreadable) {
		t.Fatal("wrong key accepted for write", err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, before) {
		t.Fatal("wrong-key write changed the file", err)
	}
	if err := reopened.Rekey(ctx, newKey); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Check(ctx); !errors.Is(err, ErrUnreadable) {
		t.Fatal("old key opened the rekeyed file", err)
	}
	if got, err := wrong.GetConnection(ctx, owner, c.Metadata.ID); err != nil || got != c {
		t.Fatal("new key could not open the rekeyed file", err)
	}
	if err := wrong.DeleteConnection(ctx, owner, c.Metadata.ID); err != nil {
		t.Fatal(err)
	}
	if items, err := wrong.ListConnections(ctx, owner); err != nil || len(items) != 0 {
		t.Fatal("deleted connection remained in the list", err)
	}
}

func TestFileStoreConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials", "providers.json")
	key := bytes.Repeat([]byte{42}, 32)
	owner := uuid.New()
	const count = 16
	results := make(chan error, count)
	for i := range count {
		store := testStore(t, path, key)
		go func() {
			results <- store.SaveConnection(t.Context(), owner, llm.Connection{
				Metadata: llm.ConnectionMetadata{ID: fmt.Sprintf("connection-%d", i), Provider: "openai", AuthType: llm.AuthAPIKey},
				APIKey:   "example-test-key",
			})
		}()
	}
	for range count {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	items, err := testStore(t, path, key).ListConnections(t.Context(), owner)
	if err != nil || len(items) != count {
		t.Fatalf("saved %d of %d connections: %v", len(items), count, err)
	}
}

func TestFileStorePreservesCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials", "providers.json")
	s := testStore(t, path, bytes.Repeat([]byte{42}, 32))
	if err := s.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{`{"version":1,"sealed":"aW52YWxpZA=="}`, `{"version":2}`, `{broken`} {
		if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveConnection(t.Context(), uuid.New(), llm.Connection{
			Metadata: llm.ConnectionMetadata{ID: "test", Provider: "openai", AuthType: llm.AuthAPIKey}, APIKey: "example-test-key",
		}); !errors.Is(err, ErrUnreadable) {
			t.Fatal("malformed file was accepted", err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != payload {
			t.Fatal("failed read changed the file", err)
		}
	}
}

package filestore_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/filestore"
)

func TestEnvironmentKeyReconciliation(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "credentials", "providers.json")
	store, err := filestore.New(path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	owner, other := uuid.New(), uuid.New()
	connection := llm.Connection{Metadata: llm.ConnectionMetadata{ID: "env-openai", Provider: "openai", AuthType: llm.AuthAPIKey}, APIKey: "old-fake-key"}
	sync := func(owner uuid.UUID, desired ...llm.Connection) {
		t.Helper()
		if err := store.SyncEnvironmentKeys(ctx, owner, desired); err != nil {
			t.Fatal(err)
		}
	}
	sync(owner, connection)
	profile := llm.Profile{ID: "work", Name: "Work", ConnectionID: connection.Metadata.ID, Model: "example"}
	if err := store.SaveProfile(ctx, owner, profile); err != nil {
		t.Fatal(err)
	}

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sync(owner, connection)
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || bytes.Contains(after, []byte(connection.APIKey)) {
		t.Fatal("unchanged sync rewrote or exposed a key", err)
	}
	if err := store.SaveConnection(ctx, owner, connection); !errors.Is(err, llm.ErrConnectionManaged) {
		t.Fatal(err)
	}
	if err := store.DeleteConnection(ctx, owner, connection.Metadata.ID); !errors.Is(err, llm.ErrConnectionManaged) {
		t.Fatal(err)
	}

	connection.APIKey = "rotated-fake-key"
	sync(owner, connection)
	service := llm.NewService(store, nil, nil)
	resolved, err := service.ResolveProfile(ctx, owner, profile.ID)
	if err != nil || resolved.Connection.APIKey != connection.APIKey {
		t.Fatal("rotation did not preserve profile resolution", err)
	}

	if err := store.SaveConnection(ctx, other, connection); err != nil {
		t.Fatal(err)
	}
	if err := store.SyncEnvironmentKeys(ctx, other, []llm.Connection{connection}); !errors.Is(err, llm.ErrConnectionConflict) {
		t.Fatal(err)
	}
	if _, err := service.ResolveProfile(ctx, owner, profile.ID); err != nil {
		t.Fatal("conflict interrupted the existing credential", err)
	}

	sync(uuid.Nil)
	disabled, err := store.GetConnection(ctx, owner, connection.Metadata.ID)
	if err != nil || disabled.APIKey != "" || !disabled.Metadata.Disabled {
		t.Fatal("removed key was retained", err)
	}
	if _, err := service.ResolveProfile(ctx, owner, profile.ID); !errors.Is(err, llm.ErrProviderUnavailable) {
		t.Fatal(err)
	}
	sync(owner, connection)
	if _, err := service.ResolveProfile(ctx, owner, profile.ID); err != nil {
		t.Fatal("reinstating key did not restore profile", err)
	}
	if err := store.DeleteProfile(ctx, owner, profile.ID); err != nil {
		t.Fatal(err)
	}
	sync(uuid.Nil)
	if _, err := store.GetConnection(ctx, owner, connection.Metadata.ID); !errors.Is(err, llm.ErrNotFound) {
		t.Fatal(err)
	}
	manual, err := store.GetConnection(ctx, other, connection.Metadata.ID)
	if err != nil || manual.Metadata.EnvironmentManaged || manual.APIKey != connection.APIKey {
		t.Fatal("manual connection was changed", err)
	}
}

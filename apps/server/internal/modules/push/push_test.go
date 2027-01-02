package push_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/push"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"go.uber.org/zap"
)

func TestExpoSendsToOwnerDevicesAndForgetsStaleTokens(t *testing.T) {
	data, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := database.PrepareSQLite(data.DatabasePath()); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(t.Context(), data.DatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Pool.Close() })
	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	devices := push.NewDevices(db.DB)
	owner, other := uuid.New(), uuid.New()
	if err := db.DB.Exec("INSERT INTO users(id,name,email,password_hash,role) VALUES(?,'Owner','owner@example.com','unused','admin')", owner.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Exec("INSERT INTO users(id,name,email,password_hash,role,deleted_at) VALUES(?,'Other','other@example.com','unused','user','2026-01-01T00:00:00.000000000Z')", other.String()).Error; err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct {
		owner uuid.UUID
		token string
	}{{owner, "ExponentPushToken[a]"}, {owner, "ExponentPushToken[gone]"}, {other, "ExponentPushToken[b]"}} {
		if err := devices.Register(t.Context(), d.owner, d.token, "ios"); err != nil {
			t.Fatal(err)
		}
	}
	if err := devices.Register(t.Context(), owner, "has space", "ios"); err == nil {
		t.Fatal("accepted an invalid token")
	}
	if err := devices.Register(t.Context(), owner, "ExponentPushToken[c]", "web"); err == nil {
		t.Fatal("accepted an unknown platform")
	}

	var mu sync.Mutex
	var batches [][]map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var batch []map[string]any
		_ = json.NewDecoder(r.Body).Decode(&batch)
		mu.Lock()
		batches = append(batches, batch)
		mu.Unlock()
		var tickets []map[string]any
		for _, m := range batch {
			if m["to"] == "ExponentPushToken[gone]" {
				tickets = append(tickets, map[string]any{"status": "error", "details": map[string]string{"error": "DeviceNotRegistered"}})
			} else {
				tickets = append(tickets, map[string]any{"status": "ok", "id": "x"})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": tickets})
	}))
	t.Cleanup(server.Close)

	expo := push.NewExpo(t.Context(), devices, server.URL, zap.NewNop().Sugar())
	send := func() []map[string]any {
		t.Helper()
		mu.Lock()
		before := len(batches)
		mu.Unlock()
		expo.Notify(push.Notification{OwnerID: owner, ProjectID: "p", SessionID: "s", Kind: push.KindApproval, Title: "Session 1", Body: "The agent is waiting for your approval."})
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			if len(batches) > before {
				batch := batches[len(batches)-1]
				mu.Unlock()
				return batch
			}
			mu.Unlock()
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("no push sent")
		return nil
	}

	first := send()
	if len(first) != 2 || first[0]["title"] != "Session 1" || first[0]["priority"] != "high" {
		t.Fatalf("batch = %v", first)
	}
	if data := first[0]["data"].(map[string]any); data["session_id"] != "s" || data["kind"] != "approval" {
		t.Fatalf("data = %v", data)
	}
	// The stale token was forgotten; the other account's device never got it.
	second := send()
	if len(second) != 1 || second[0]["to"] != "ExponentPushToken[a]" {
		t.Fatalf("second batch = %v", second)
	}
	expo.Close()

	if err := devices.Unregister(t.Context(), owner, "ExponentPushToken[a]"); err != nil {
		t.Fatal(err)
	}
}

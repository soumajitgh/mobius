package sessionapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/session/sessionapi"
)

func TestSessionListLifecycleFiltersSortsAndCounts(t *testing.T) {
	f := newSessionsFixture(t)
	now := time.Now().UTC()

	alpha := &session.Session{
		ID: "s11111111111", ProjectID: f.project.ID, OwnerID: f.ownerID,
		Title: "Zebra task", Status: session.Ready,
		CreatedAt: now.Add(-3 * time.Hour), UpdatedAt: now.Add(-1 * time.Hour),
	}
	beta := &session.Session{
		ID: "s22222222222", ProjectID: f.project.ID, OwnerID: f.ownerID,
		Title: "Alpha task", Status: session.Starting,
		CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour),
	}
	gamma := &session.Session{
		ID: "s33333333333", ProjectID: f.project.ID, OwnerID: f.ownerID,
		Title: "Failed task", Status: session.Failed,
		StarredAt: now,
		CreatedAt: now.Add(-1 * time.Hour), UpdatedAt: now.Add(-3 * time.Hour),
	}
	f.hub.items[alpha.ID] = alpha
	f.hub.items[beta.ID] = beta
	f.hub.items[gamma.ID] = gamma
	f.hub.running[alpha.ID] = true

	// Query matching project name should return all 3 sessions with counts.
	rec := f.do(http.MethodGet, "/api/v1/sessions?query=mobius&sort=title", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions?query=mobius got %d: %s", rec.Code, rec.Body.String())
	}
	var all sessionapi.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&all); err != nil {
		t.Fatal(err)
	}
	if all.Total == nil || *all.Total != 3 || len(all.Sessions) != 3 {
		t.Fatalf("expected 3 sessions, got total=%v len=%d", all.Total, len(all.Sessions))
	}
	if all.Sessions[0].Title != "Alpha task" || all.Sessions[1].Title != "Failed task" || all.Sessions[2].Title != "Zebra task" {
		t.Fatalf("expected alphabetical title sort, got %q, %q, %q", all.Sessions[0].Title, all.Sessions[1].Title, all.Sessions[2].Title)
	}
	if all.Counts == nil || all.Counts.All != 3 || all.Counts.Running != 1 || all.Counts.Starting != 1 || all.Counts.Failed != 1 || all.Counts.Idle != 0 {
		t.Fatalf("unexpected counts: %+v", all.Counts)
	}

	// Filter by running keeps only alpha while preserving counts across all lifecycles.
	rec = f.do(http.MethodGet, "/api/v1/sessions?filter=running", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions?filter=running got %d: %s", rec.Code, rec.Body.String())
	}
	var running sessionapi.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&running); err != nil {
		t.Fatal(err)
	}
	if len(running.Sessions) != 1 || running.Sessions[0].Id != alpha.ID {
		t.Fatalf("expected only alpha in running filter, got %+v", running.Sessions)
	}
	if running.Total == nil || *running.Total != 1 || running.Counts == nil || running.Counts.All != 3 {
		t.Fatalf("expected total=1 and counts.all=3, got total=%v counts=%+v", running.Total, running.Counts)
	}

	// Filter by starred returns only gamma.
	rec = f.do(http.MethodGet, "/api/v1/sessions?filter=starred", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions?filter=starred got %d: %s", rec.Code, rec.Body.String())
	}
	var starred sessionapi.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&starred); err != nil {
		t.Fatal(err)
	}
	if len(starred.Sessions) != 1 || starred.Sessions[0].Id != gamma.ID {
		t.Fatalf("expected only gamma in starred filter, got %+v", starred.Sessions)
	}

	// Cursor pagination under title sort works cleanly.
	rec = f.do(http.MethodGet, "/api/v1/sessions?sort=title&limit=2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET page 1 got %d: %s", rec.Code, rec.Body.String())
	}
	var page1 sessionapi.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&page1); err != nil {
		t.Fatal(err)
	}
	if len(page1.Sessions) != 2 || page1.NextCursor == nil {
		t.Fatalf("expected 2 items and next_cursor, got len=%d cursor=%v", len(page1.Sessions), page1.NextCursor)
	}
	rec = f.do(http.MethodGet, "/api/v1/sessions?sort=title&limit=2&cursor="+*page1.NextCursor, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET page 2 got %d: %s", rec.Code, rec.Body.String())
	}
	var page2 sessionapi.SessionList
	if err := json.NewDecoder(rec.Body).Decode(&page2); err != nil {
		t.Fatal(err)
	}
	if len(page2.Sessions) != 1 || page2.Sessions[0].Id != alpha.ID || page2.NextCursor != nil {
		t.Fatalf("expected final item alpha with nil cursor, got %+v", page2)
	}
}

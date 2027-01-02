package restapi_test

import (
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
)

func TestCatalogExcludesRemovedModelsWithoutDeletingPresets(t *testing.T) {
	f := newSessionsFixture(t)
	p := llm.Profile{ID: "old", Name: "Old", ConnectionID: "conn-openai", Model: "retired"}
	if err := f.llm.SaveProfile(t.Context(), f.ownerID, p); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/models", "/api/v1/providers/openai/connections/conn-openai/models"} {
		w := f.do("GET", path, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), "retired") || !strings.Contains(w.Body.String(), "gpt-4o") {
			t.Fatalf("%s returned %d %s", path, w.Code, w.Body)
		}
	}
	if w := f.do("GET", "/api/v1/profiles/old", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "retired") {
		t.Fatalf("saved profile returned %d %s", w.Code, w.Body)
	}
	if w := f.do("POST", "/api/v1/profiles", `{"connection_id":"conn-openai","model":"retired"}`); w.Code != 400 {
		t.Fatalf("saving removed model returned %d %s", w.Code, w.Body)
	}
	if w := f.do("GET", "/api/v1/providers/anthropic/connections/conn-openai/models", ""); w.Code != 404 {
		t.Fatalf("wrong provider returned %d %s", w.Code, w.Body)
	}
}

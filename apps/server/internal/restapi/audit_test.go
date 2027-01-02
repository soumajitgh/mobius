package restapi_test

import (
	llmhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/llm/httpapi"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

func TestSessionPageLongLabels(t *testing.T) {
	f := newProjectFixture(t)
	p := decodeBody[projecthttp.Project](t, f.expect(f.do("POST", "/api/v1/projects", f.token, `{"name":"Audit"}`), 201, ""))
	for _, id := range []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb"} {
		f.sessions.list = append(f.sessions.list, session.Session{ID: id, Title: strings.Repeat("é", 65) + id[:1], OwnerID: f.owner, ProjectID: p.Id, Status: session.Ready})
	}
	path := "/api/v1/sessions?sort=title&limit=1"
	page := func(path string) sessionhttp.SessionList {
		return decodeBody[sessionhttp.SessionList](t, f.expect(f.do("GET", path, f.token, ""), 200, ""))
	}
	a := page(path)
	b := page(path + "&cursor=" + *a.NextCursor)
	if a.Sessions[0].Id == b.Sessions[0].Id || b.NextCursor != nil {
		t.Fatal("cursor repeated")
	}
	f.expect(f.do("PATCH", "/api/v1/sessions/aaaaaaaaaaaa", f.token, `{"starred":true,"profile_id":"model"}`), 400, "invalid_input")
	if !f.sessions.list[0].StarredAt.IsZero() {
		t.Fatal("partial write")
	}
	f.expect(f.do("GET", "/api/v1/sessions?limti=1", f.token, ""), 400, "limti")
}

func TestProfileLifecycle(t *testing.T) {
	f := newSessionsFixture(t)
	get := func(path string) string {
		w := f.do("GET", "/api/v1/"+path, "")
		if w.Code != 200 {
			t.Fatalf("%s %d %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	catalog := decodeBody[llmhttp.ModelList](t, get("models"))
	if len(catalog.Items) == 0 {
		t.Fatal("no models")
	}
	model := catalog.Items[0]
	get("models/" + model.ID)
	get("providers/" + model.ProviderID + "/connections/" + model.ConnectionID + "/models")
	body := `{"name":"Test","model":"` + model.Model + `","connection_id":"` + model.ConnectionID + `"}`
	w := f.do("POST", "/api/v1/profiles", body)
	if w.Code != 201 {
		t.Fatal(w.Body)
	}
	path := w.Header().Get("Location")
	if w = f.do("PATCH", path, `{"name":"Work","starred":true}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	p := decodeBody[llmhttp.LLMProfile](t, f.do("GET", path, "").Body.String())
	if p.Name != "Work" || !p.Starred {
		t.Fatal(p)
	}
	if w = f.do("DELETE", path, ""); w.Code != 204 {
		t.Fatal(w.Body)
	}
	if w = f.do("GET", path, ""); w.Code != 404 {
		t.Fatal(w.Body)
	}
}

func TestSessionIdempotency(t *testing.T) {
	f := newSessionsFixture(t)
	post := func(body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("POST", "/api/v1/sessions", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+f.token)
		request.Header.Set("Idempotency-Key", "test-session-key")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, request)
		return w
	}
	payload := `{"project_id":"` + f.project.ID + `"`
	a, b := post(payload+"}"), post(payload+"}")
	if a.Code != 201 || a.Header().Get("Location") == "" || a.Body.String() != b.Body.String() {
		t.Fatalf("replay mismatch %s %s", a.Body, b.Body)
	}
	if w := post(payload + `,"harness":"codex"}`); w.Code != 409 || !strings.Contains(w.Body.String(), "idempotency_conflict") {
		t.Fatal(w.Body)
	}
}

func TestProjectListFilters(t *testing.T) {
	f := newProjectFixture(t)
	const base = "/api/v1/projects"
	for _, name := range []string{"Apex", "App", "Mobile"} {
		p := decodeBody[projecthttp.Project](t, f.expect(f.do("POST", base, f.token, `{"name":"`+name+`"}`), 201, ""))
		if name == "App" {
			f.expect(f.do("PATCH", base+"/"+p.Id, f.token, `{"starred":true,"description":"web"}`), 200, "web")
		}
	}
	for param, want := range map[string]string{"true": "App", "false": "Apex"} {
		list := decodeBody[projecthttp.ProjectList](t, f.expect(f.do("GET", base+"?query=ap&starred="+param+"&sort=name", f.token, ""), 200, ""))
		if len(list.Projects) != 1 || list.Projects[0].Name != want {
			t.Fatalf("starred=%s: %+v", param, list)
		}
	}
}

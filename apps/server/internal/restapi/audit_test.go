package restapi_test

import (
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
)

func TestSessionPageLongLabels(t *testing.T) {
	f := newProjectFixture(t)
	p := decodeBody[restapi.Project](t, f.expect(f.do("POST", "/api/v1/projects", f.token, `{"name":"Audit"}`), 201, ""))
	for _, id := range []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb"} {
		f.sessions.list = append(f.sessions.list, session.Session{ID: id, Title: strings.Repeat("é", 65) + id[:1], OwnerID: f.owner, ProjectID: p.Id, Status: session.Ready})
	}
	path := "/api/v1/sessions?sort=title&limit=1"
	page := func(path string) restapi.SessionList {
		return decodeBody[restapi.SessionList](t, f.expect(f.do("GET", path, f.token, ""), 200, ""))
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

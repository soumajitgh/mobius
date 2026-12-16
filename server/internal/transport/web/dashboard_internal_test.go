package web

import (
	"net/url"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/transport/web/templates/pages"
)

type dashboardSessions struct{ monitorSessions }

func (dashboardSessions) Live(id string) bool    { return id != "stopped" }
func (dashboardSessions) Running(id string) bool { return id == "working" }

func TestDashboardStatusAndPaging(t *testing.T) {
	a := projectAdmin{Projects: Projects{Sessions: dashboardSessions{}}}
	var entries []sessionEntry
	for _, id := range []string{"working", "starting", "stopped", "live", "failed", "a", "b", "c", "d"} {
		s := session.Session{ID: id, ProjectID: "p", Status: session.Ready}
		switch id {
		case "starting":
			s.Status = session.Starting
		case "failed":
			s.Status = session.Failed
		}
		entries = append(entries, sessionEntry{Session: s})
	}
	names := map[string]string{"p": "Zeta", "q": "Beta", "r": "Alpha"}
	var view pages.DashboardView
	a.populateDashboard(&view, entries, names, url.Values{"status": {"running"}})
	if len(view.Rows) != 5 || view.Rows[0].Status != "working" || !view.More {
		t.Fatalf("running page: %+v", view)
	}
	for i, want := range []int{9, 6, 1, 1, 1} {
		if view.Filters[i].Count != want {
			t.Fatalf("filter %s: got %d, want %d", view.Filters[i].Key, view.Filters[i].Count, want)
		}
	}
	if len(view.Projects) != 3 || view.Projects[0].Count != 9 || view.Projects[0].Activity == "" || view.Projects[1].Activity != "" || view.Projects[1].Name != "Alpha" {
		t.Fatalf("projects: %+v", view.Projects)
	}
	var next pages.DashboardView
	a.populateDashboard(&next, entries, names, url.Values{"status": {"running"}, "page": {"2"}})
	if len(next.Rows) != 1 || next.Rows[0].ID != "d" || next.More {
		t.Fatalf("next page: %+v", next)
	}
}

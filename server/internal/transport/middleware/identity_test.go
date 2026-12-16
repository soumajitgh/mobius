package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
)

func TestGuards(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	r := httptest.NewRequest("POST", "https://example.test/web/logout", nil)
	for _, origin := range []string{"", "https://foreign.test", "https://example.test"} {
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		CSRF(next).ServeHTTP(w, r)
		if (w.Code == 204) != (origin == "https://example.test") {
			t.Fatal(origin, w.Code)
		}
	}
	w := httptest.NewRecorder()
	Role("admin")(next).ServeHTTP(w, With(r, identity.Principal{User: identity.Account{Role: "user"}}))
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	h := Limit()(next)
	for range 11 {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
	}
	if w.Code != 429 {
		t.Fatal(w.Code)
	}
}

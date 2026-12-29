package web_test

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
)

func TestPasswordRecovery(t *testing.T) {
	handler, ids, session, _ := setupDevicesTest(t)
	const path = "/web/forgot-password"
	const server = "https://example.org"
	request := func(origin string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		method := "GET"
		if form != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, server+path, strings.NewReader(form.Encode()))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	token := base64.StdEncoding.EncodeToString(make([]byte, 32))
	verify := url.Values{"secret_token": {token}}
	reset := url.Values{"password": {"brand new password"}, "password_confirmation": {"brand new password"}}
	if w := request(server, nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "MOBIUS_SECRET_TOKEN") || strings.Contains(w.Body.String(), "new-password") {
		t.Fatal("unexpected initial form", w.Code)
	}
	if w := request("https://elsewhere.example", verify, nil); w.Code != 403 {
		t.Fatal("CSRF", w.Code)
	}
	if w := request(server, reset, nil); w.Code != 401 {
		t.Fatal("unverified", w.Code)
	}
	if w := request(server, url.Values{"secret_token": {"wrong-secret"}}, nil); w.Code != 401 || strings.Contains(w.Body.String(), "wrong-secret") || len(w.Result().Cookies()) != 0 {
		t.Fatal("invalid token", w.Code)
	}
	w := request(server, verify, nil)
	if w.Code != 303 || w.Header().Get("Location") != path || len(w.Result().Cookies()) != 1 || strings.Contains(w.Body.String(), token) {
		t.Fatal("verification", w.Code)
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != path || cookie.Value == token || cookie.MaxAge != 300 {
		t.Fatal("invalid cookie")
	}
	if w := request(server, nil, cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "new-password") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("password form", w.Code)
	}
	for _, bad := range []url.Values{
		{"password": {"short"}, "password_confirmation": {"short"}},
		{"password": {"new password"}, "password_confirmation": {"mismatch"}},
	} {
		if w := request(server, bad, cookie); w.Code != 400 {
			t.Fatal("validation", w.Code)
		}
	}
	if w := request(server, reset, cookie); w.Code != 303 || w.Header().Get("Location") != "/web/signin" {
		t.Fatal("reset", w.Code)
	}
	if w := request(server, reset, cookie); w.Code != 401 {
		t.Fatal("replay", w.Code)
	}
	for _, c := range session {
		switch c.Name {
		case "mobius_access":
			if _, err := ids.Authenticate(t.Context(), c.Value); err == nil {
				t.Fatal("old access token accepted")
			}
		case "mobius_refresh":
			if _, err := ids.Refresh(t.Context(), c.Value); err == nil {
				t.Fatal("old refresh token accepted")
			}
		}
	}
	login := func(password string) error {
		_, err := ids.Login(t.Context(), identity.LoginInput{Email: "ada@example.com", Password: password}, "", "", true)
		return err
	}
	if !errors.Is(login("a sufficiently long passphrase"), identity.ErrDenied) {
		t.Fatal("old password accepted")
	}
	if err := login(reset.Get("password")); err != nil {
		t.Fatal(err)
	}
}

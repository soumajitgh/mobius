package restapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/go-chi/chi/v5"
)

type probeRequest struct {
	Cursor string      `query:"cursor" pattern:"^[a-z]+$"`
	Limit  int         `query:"limit" minimum:"1" maximum:"5" default:"3"`
	Flag   onByDefault `query:"flag"`
	Sort   string      `query:"sort" enum:"up,down" default:"up"`
	Text   string      `query:"text" maxLength:"4"`
	Body   struct {
		Name string `json:"name" maxLength:"2"`
		Next *struct {
			Count int `json:"count"`
		} `json:"next,omitempty"`
	}
}

type probeResult struct {
	Limit int    `json:"limit"`
	Flag  bool   `json:"flag"`
	Sort  string `json:"sort"`
	Text  string `json:"text"`
	Name  string `json:"name"`
}

func probeRouter() http.Handler {
	r := chi.NewRouter()
	register(NewSpec().Public(r), operation{ID: "probe", Method: http.MethodPost, Path: "/probe", BodyLimit: 64},
		func(_ context.Context, in *probeRequest) (*response[probeResult], error) {
			return respond(probeResult{in.Limit, in.Flag.on(), in.Sort, in.Text, in.Body.Name}), nil
		})
	register(NewSpec().Public(r), operation{ID: "probeOptional", Method: http.MethodPost, Path: "/optional"},
		func(_ context.Context, in *bodyInput[*probeResult]) (*response[bool], error) {
			return respond(in.Body != nil), nil
		})
	return r
}

func TestRegisterReadsRequestsStrictly(t *testing.T) {
	const ok = `{"name":"Ada"}`
	const invalidBody = `"code":"invalid_input","fields":{"body":"invalid"}`
	router := probeRouter()
	for _, tc := range []struct {
		name, target, body string
		status             int
		want               string
	}{
		// The handler, not the documented maxLength, decides about body fields.
		{"defaults", "/probe", ok, 200, `{"limit":3,"flag":true,"sort":"up","text":"","name":"Ada"}`},
		{"query", "/probe?limit=5&flag=false&sort=down&text=+four+", ok, 200, `"limit":5,"flag":false,"sort":"down","text":" four "`},
		{"empty text", "/probe?text=", ok, 200, `"text":""`},
		{"text without a value", "/probe?text&limit=5", ok, 200, `"limit":5,"flag":true,"sort":"up","text":""`},
		{"unknown parameter", "/probe?other=1", ok, 400, `"other":"unknown"`},
		{"unknown field", "/probe", `{"name":"Ada","other":1}`, 400, invalidBody},
		{"unknown nested field", "/probe", `{"name":"Ada","next":{"other":1}}`, 400, invalidBody},
		{"wrong type", "/probe", `{"name":1}`, 400, invalidBody},
		{"trailing data", "/probe", ok + ok, 400, invalidBody},
		{"null", "/probe", "null", 400, invalidBody},
		{"missing body", "/probe", "", 400, invalidBody},
		{"malformed", "/probe", "{", 400, invalidBody},
		{"large body", "/probe", `{"name":"` + strings.Repeat("a", 64) + `"}`, 413, `"code":"body_too_large"`},
		{"malformed query", "/probe?limit=%zz", ok, 400, `"fields":{"query":"invalid"}`},
		{"text for a number", "/probe?limit=two", ok, 400, `"fields":{"limit":"invalid"}`},
		{"empty number", "/probe?limit=", ok, 400, `"fields":{"limit":"invalid"}`},
		{"too small", "/probe?limit=0", ok, 400, `"fields":{"limit":"invalid"}`},
		{"too large", "/probe?limit=6", ok, 400, `"fields":{"limit":"invalid"}`},
		{"repeated", "/probe?limit=1&limit=2", ok, 400, `"fields":{"limit":"invalid"}`},
		{"other boolean", "/probe?flag=1", ok, 400, `"fields":{"flag":"invalid"}`},
		{"other choice", "/probe?sort=left", ok, 400, `"fields":{"sort":"invalid"}`},
		{"long text", "/probe?text=fiver", ok, 400, `"fields":{"text":"max"}`},
		{"several", "/probe?limit=0&flag=1&cursor=", ok, 400, `"fields":{"flag":"invalid","limit":"invalid"}`},
		{"empty cursor", "/probe?cursor=", ok, 400, `"code":"invalid_cursor"`},
		{"optional body", "/optional", "", 200, "false"},
		{"blank optional body", "/optional", " \n", 200, "false"},
		{"blank body", "/probe", " \n", 400, invalidBody},
		{"null optional body", "/optional", "null", 400, invalidBody},
		{"empty optional body", "/optional", "{}", 200, "true"},
		{"malformed optional body", "/optional", "[]", 400, invalidBody},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.target, strings.NewReader(tc.body))
			req.Header.Set("Accept", "text/html")
			req.Header.Set("Content-Type", "text/plain")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("got %d %s, want %d with %s", rec.Code, rec.Body, tc.status, tc.want)
			}
			contentType := "application/json"
			if tc.status != http.StatusOK {
				contentType = "application/problem+json"
			}
			if got := rec.Header().Get("Content-Type"); got != contentType {
				t.Errorf("Content-Type = %q, want %q", got, contentType)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			if !json.Valid(rec.Body.Bytes()) {
				t.Errorf("body is not JSON: %s", rec.Body)
			}
		})
	}
}

func TestRegisterAnswersUnreadableBody(t *testing.T) {
	body := io.MultiReader(strings.NewReader(`{"name":`), iotest.ErrReader(io.ErrUnexpectedEOF))
	rec := httptest.NewRecorder()
	probeRouter().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/probe", body))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"fields":{"body":"invalid"}`) {
		t.Errorf("got %d %s, want 400 for the body", rec.Code, rec.Body)
	}
}

func TestResponseFormats(t *testing.T) {
	r := probeRouter()
	timeout := apiTimeout(0)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	handshake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = acceptSocket(w, r) })
	for _, tc := range []struct {
		name       string
		handler    http.Handler
		path, body string
		status     int
		code       string
	}{
		{"success", r, "/probe", `{"name":"Ada"}`, 200, ""},
		{"query", r, "/probe?limit=99", `{}`, 400, "invalid_input"},
		{"body", r, "/probe", `{"unknown":1}`, 400, "invalid_input"},
		{"timeout", timeout, "/", "", 504, "request_timeout"},
		{"handshake", handshake, "/", "", 426, "invalid_input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)))
			if rec.Code != tc.status {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
			}
			if tc.code == "" {
				var result Envelope[probeResult]
				if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.Data.Name != "Ada" {
					t.Fatalf("success %s, %v", rec.Body.String(), err)
				}
				return
			}
			var p Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Status != tc.status || p.Code != tc.code || p.Type != "about:blank" || p.Title == "" || rec.Header().Get("Content-Type") != "application/problem+json" {
				t.Fatalf("problem %s, %v", rec.Body.String(), err)
			}
		})
	}
}

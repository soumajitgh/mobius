package restapi

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"go.uber.org/zap"
	"gopkg.in/yaml.v3"
)

func TestContractIsCurrent(t *testing.T) {
	want, err := Contract()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("packages/api/openapi.yaml does not match the routes; run make generate")
	}
}

// Swagger UI fills its request editor from these examples.
func TestContractHasRequestExamples(t *testing.T) {
	raw, err := Contract()
	if err != nil {
		t.Fatal(err)
	}
	type schema struct {
		Ref        string `yaml:"$ref"`
		Properties map[string]struct {
			Example any `yaml:"example"`
		} `yaml:"properties"`
	}
	var doc struct {
		Paths map[string]map[string]struct {
			RequestBody struct {
				Content map[string]struct {
					Schema schema `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"requestBody"`
		} `yaml:"paths"`
		Components struct {
			Schemas map[string]schema `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	bodies := 0
	for path, methods := range doc.Paths {
		for method, operation := range methods {
			body, ok := operation.RequestBody.Content["application/json"]
			if !ok {
				continue
			}
			bodies++
			found := false
			for _, property := range doc.Components.Schemas[filepath.Base(body.Schema.Ref)].Properties {
				found = found || property.Example != nil
			}
			if !found {
				t.Errorf("%s %s has no example in its request body", method, path)
			}
		}
	}
	if bodies == 0 {
		t.Error("found no request bodies")
	}
}

func docsRouter(t *testing.T, cfg config.Config) http.Handler {
	t.Helper()
	journal := event.New(16)
	return Router(t.Context(), Services{
		System:       system.New(journal, time.Now),
		Journal:      journal,
		SystemStream: NewSystemStream(journal),
		Config:       cfg,
		Logger:       zap.NewNop().Sugar(),
	})
}

func TestDevelopmentServesAPIDocs(t *testing.T) {
	router := docsRouter(t, config.Config{})
	get := func(path, contentType string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), contentType) {
			t.Fatalf("GET %s = %d %q, want 200 %s", path, rec.Code, rec.Header().Get("Content-Type"), contentType)
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self';") {
			t.Errorf("GET %s has no script policy", path)
		}
		body := io.Reader(rec.Body)
		if rec.Header().Get("Content-Encoding") == "gzip" {
			var err error
			if body, err = gzip.NewReader(body); err != nil {
				t.Fatal(err)
			}
		}
		text, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}

	page := get("/docs", "text/html")
	assets := regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(assets) != 4 {
		t.Errorf("page loads %d files, want 4", len(assets))
	}
	for _, asset := range assets {
		get(asset[1], "")
	}
	script := get("/docs/init.js", "text/javascript")
	for _, setting := range []string{"'/openapi.json'", "validatorUrl: null", "docExpansion: 'full'"} {
		if !strings.Contains(script, setting) {
			t.Errorf("init.js missing %q", setting)
		}
	}

	var doc struct {
		OpenAPI string                     `json:"openapi"`
		Servers []struct{ URL string }     `json:"servers"`
		Paths   map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal([]byte(get("/openapi.json", "application/json")), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.0.3" || len(doc.Servers) != 1 || doc.Servers[0].URL != "/" || doc.Paths["/healthz"] == nil {
		t.Errorf("openapi %q, servers %v, %d paths", doc.OpenAPI, doc.Servers, len(doc.Paths))
	}
}

func TestProductionHidesAPIDocs(t *testing.T) {
	router := docsRouter(t, config.Config{Production: true, Proxy: netip.MustParsePrefix("127.0.0.1/32")})
	for _, path := range []string{"/docs", "/docs/init.js", "/docs/swagger-ui-bundle.js", "/openapi.json"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("X-Forwarded-Proto", "https")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
			t.Errorf("GET %s = %d %s, want a JSON 404", path, rec.Code, rec.Body)
		}
	}
}

func TestContractResponseFormats(t *testing.T) {
	raw, err := Contract()
	if err != nil {
		t.Fatal(err)
	}
	type schema struct {
		Ref        string         `yaml:"$ref"`
		Required   []string       `yaml:"required"`
		Properties map[string]any `yaml:"properties"`
	}
	type responseSpec struct {
		Headers map[string]any `yaml:"headers"`
		Ref     string         `yaml:"$ref"`
		Content map[string]struct {
			Schema schema `yaml:"schema"`
		} `yaml:"content"`
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]responseSpec `yaml:"responses"`
		} `yaml:"paths"`
		Components struct {
			Schemas   map[string]schema       `yaml:"schemas"`
			Responses map[string]responseSpec `yaml:"responses"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Components.Responses["Problem"].Content["application/problem+json"].Schema.Ref != httpkit.SchemaPrefix+"Problem" {
		t.Fatal("missing shared problem schema")
	}
	for path, methods := range doc.Paths {
		for method, op := range methods {
			if op.Responses["default"].Ref != httpkit.ProblemRef {
				t.Errorf("%s %s lacks default problem", method, path)
			}
			for status, res := range op.Responses {
				if (status == "201" || status == "202") && (res.Headers["Location"] == nil || res.Content["application/json"].Schema.Ref == "") {
					t.Errorf("%s %s %s needs a Location and response body", method, path, status)
				}
				switch {
				case status == "default" || status >= "400":
					if res.Ref != httpkit.ProblemRef {
						t.Errorf("%s %s %s lacks problem reference", method, path, status)
					}
				case status == "204" || status == "304":
					if len(res.Content) > 0 {
						t.Errorf("%s %s %s has a body", method, path, status)
					}
				default:
					if media, ok := res.Content["application/json"]; ok {
						body := doc.Components.Schemas[strings.TrimPrefix(media.Schema.Ref, httpkit.SchemaPrefix)]
						if body.Properties["data"] == nil || !slices.Contains(body.Required, "data") {
							t.Errorf("%s %s %s lacks required data", method, path, status)
						}
					}
				}
			}
		}
	}
}

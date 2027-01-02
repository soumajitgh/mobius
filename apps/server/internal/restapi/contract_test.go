package restapi

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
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

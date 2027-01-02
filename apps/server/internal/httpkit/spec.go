// Package httpkit provides the shared HTTP, OpenAPI (Huma), problem detail,
// pagination, idempotency, and WebSocket handshake primitives used by Mobius
// API modules.
package httpkit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"gopkg.in/yaml.v3"
)

const (
	apiVersion = "0.1.0"
	// SchemaPrefix is the JSON pointer prefix for OpenAPI component schemas.
	SchemaPrefix = "#/components/schemas/"
	// ProblemRef is the JSON pointer to the shared Problem response.
	ProblemRef = "#/components/responses/Problem"
)

const (
	schemaPrefix = SchemaPrefix
	problemRef   = ProblemRef
)

// Spec is the OpenAPI document of the routes registered through its groups.
// packages/api/openapi.yaml is its export.
type Spec struct {
	config     huma.Config
	websockets map[string]any
}

// Group mounts typed operations on a chi router and describes them in a Spec.
type Group struct {
	api      huma.API
	security []map[string][]string
}

// NewSpec returns a document without operations.
func NewSpec() *Spec {
	schemas := huma.NewMapRegistry(schemaPrefix, huma.DefaultSchemaNamer)
	websockets := map[string]any{}
	doc := &huma.OpenAPI{
		// Huma builds OpenAPI 3.1. JSON and YAML export 3.0.3.
		OpenAPI: "3.1.0",
		Info:    &huma.Info{Title: "Mobius API", Version: apiVersion, Description: apiDescription},
		Servers: []*huma.Server{{
			URL:         "{origin}",
			Description: "Your Mobius server",
			Variables: map[string]*huma.ServerVariable{"origin": {
				Default:     "http://127.0.0.1:8080",
				Description: "Scheme, host and port of the Mobius server, with no trailing slash.",
			}},
		}},
		Tags: apiTags,
		Components: &huma.Components{
			Schemas: schemas,
			Responses: map[string]*huma.Response{"Problem": {
				Description: problemDescription,
				Content: map[string]*huma.MediaType{
					"application/problem+json": {Schema: schemas.Schema(reflect.TypeFor[Problem](), true, "")},
				},
			}},
			SecuritySchemes: map[string]*huma.SecurityScheme{
				"Bearer": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
			},
		},
		Extensions: map[string]any{"x-websockets": websockets},
	}
	return &Spec{
		config:     huma.Config{OpenAPI: doc, Formats: map[string]huma.Format{"application/json": jsonFormat, "json": jsonFormat}},
		websockets: websockets,
	}
}

// RegisterWebSocket documents a WebSocket stream under x-websockets and registers
// its server and client frame schemas in the OpenAPI document.
func (s *Spec) RegisterWebSocket(path string, serverTypes, clientTypes []reflect.Type) {
	r := s.config.Components.Schemas
	entry := map[string]any{}
	if len(serverTypes) > 0 {
		list := make([]*huma.Schema, 0, len(serverTypes))
		for _, t := range serverTypes {
			list = append(list, r.Schema(t, true, ""))
		}
		entry["server"] = list
	}
	if len(clientTypes) > 0 {
		list := make([]*huma.Schema, 0, len(clientTypes))
		for _, t := range clientTypes {
			list = append(list, r.Schema(t, true, ""))
		}
		entry["client"] = list
	}
	s.websockets[path] = entry
}

// Public groups operations that need no access token.
func (s *Spec) Public(r chi.Router) Group {
	api := humachi.New(r, s.config)
	api.UseMiddleware(s.prepareRequest)
	return Group{api: api}
}

// Authenticated groups operations on a router that already checks access tokens.
func (s *Spec) Authenticated(r chi.Router) Group {
	g := s.Public(r)
	g.security = []map[string][]string{{"Bearer": {}}}
	return g
}

// JSON exports the document as OpenAPI 3.0.3, for the server that serves it.
func (s *Spec) JSON() ([]byte, error) {
	doc, err := s.export()
	if err != nil {
		return nil, err
	}
	doc["servers"] = []any{map[string]any{"url": "/"}}
	return json.Marshal(doc)
}

// YAML exports the document as OpenAPI 3.0.3 with sorted keys.
func (s *Spec) YAML() ([]byte, error) {
	doc, err := s.export()
	if err != nil {
		return nil, err
	}
	// Readers expect the overview before the operations, and those before the schemas.
	var root yaml.Node
	root.Kind = yaml.MappingNode
	for _, key := range []string{"openapi", "info", "servers", "tags", "paths", "components", "x-websockets"} {
		var name, value yaml.Node
		if err := name.Encode(key); err != nil {
			return nil, err
		}
		if err := value.Encode(doc[key]); err != nil {
			return nil, err
		}
		root.Content = append(root.Content, &name, &value)
	}
	if len(root.Content)/2 != len(doc) {
		return nil, fmt.Errorf("the OpenAPI document has a section that YAML does not export")
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}

func (s *Spec) export() (map[string]any, error) {
	finishSchemas(s.config.Components.Schemas)
	raw, err := s.config.OpenAPI.Downgrade()
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	describeOnce(doc["paths"].(map[string]any))
	return normalize(doc).(map[string]any), nil
}

// describeOnce leaves a parameter's or header's description on the parameter.
// Huma also, or only, puts it on the schema.
func describeOnce(paths map[string]any) {
	hoist := func(value any) {
		item := value.(map[string]any)
		// No parameter is a list, so explode has no effect.
		delete(item, "explode")
		schema := item["schema"].(map[string]any)
		if text, ok := schema["description"]; ok {
			item["description"] = text
			delete(schema, "description")
		}
	}
	for _, methods := range paths {
		for _, value := range methods.(map[string]any) {
			operation := value.(map[string]any)
			parameters, _ := operation["parameters"].([]any)
			for _, parameter := range parameters {
				hoist(parameter)
			}
			for _, response := range operation["responses"].(map[string]any) {
				headers, _ := response.(map[string]any)["headers"].(map[string]any)
				for _, header := range headers {
					hoist(header)
				}
			}
		}
	}
}

// finishSchemas adds what Huma leaves out of struct schemas: the description in
// the doc tag of a blank field, and room for response fields added later.
func finishSchemas(r huma.Registry) {
	for name, s := range r.Map() {
		if open, ok := s.AdditionalProperties.(bool); ok && !open && s.Extensions[closedSchema] == nil {
			s.AdditionalProperties = nil
		}
		t := r.TypeFromRef(schemaPrefix + name)
		if t == nil || t.Kind() != reflect.Struct {
			continue
		}
		if f, ok := t.FieldByName("_"); ok {
			s.Description = f.Tag.Get("doc")
		}
	}
}

// closedSchema marks the schemas of request bodies, which reject unknown fields.
const closedSchema = "x-closed"

// closeSchema marks s and the schemas it refers to as closed.
func closeSchema(r huma.Registry, s *huma.Schema) {
	if s == nil {
		return
	}
	if s.Ref != "" {
		s = r.SchemaFromRef(s.Ref)
	}
	if s.Type == huma.TypeObject && s.Extensions[closedSchema] == nil {
		if s.Extensions == nil {
			s.Extensions = map[string]any{}
		}
		s.Extensions[closedSchema] = true
		for _, property := range s.Properties {
			closeSchema(r, property)
		}
	}
	closeSchema(r, s.Items)
}

// normalize rewrites the parts of a downgraded document that OpenAPI 3.0 reads
// differently: it ignores the siblings of a $ref, has no null type and calls
// base64 text byte. It also gives numbers a type that YAML writes as a number.
func normalize(value any) any {
	switch v := value.(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		if f, err := v.Float64(); err == nil {
			return f
		}
	case []any:
		for i := range v {
			v[i] = normalize(v[i])
		}
	case map[string]any:
		delete(v, closedSchema)
		delete(v, "x-contentMediaType")
		if v["format"] == "base64" {
			v["format"] = "byte"
		}
		for key, child := range v {
			v[key] = normalize(child)
		}
		if options, ok := v["anyOf"].([]any); ok && len(options) == 2 {
			if null, ok := options[1].(map[string]any); ok && null["type"] == "null" {
				delete(v, "anyOf")
				v["allOf"] = options[:1]
				v["nullable"] = true
			}
		}
		if ref, ok := v["$ref"].(string); ok && len(v) > 1 {
			delete(v, "$ref")
			v["allOf"] = []any{map[string]any{"$ref": ref}}
		}
	}
	return value
}

// EnumSchema describes a string type by its values.
func EnumSchema[T ~string](values []T) *huma.Schema {
	s := &huma.Schema{Type: huma.TypeString}
	for _, v := range values {
		s.Enum = append(s.Enum, string(v))
	}
	return s
}

// NamedSchema registers s as a component and returns a reference to it.
func NamedSchema(r huma.Registry, name string, s *huma.Schema) *huma.Schema {
	if r.Map()[name] == nil {
		r.Map()[name] = s
	}
	return &huma.Schema{Ref: schemaPrefix + name}
}

// NullableRef lets a property that refers to an object be null, which struct
// tags cannot express.
func NullableRef(s *huma.Schema, property string) *huma.Schema {
	p := s.Properties[property]
	s.Properties[property] = &huma.Schema{
		Description: p.Description,
		AnyOf:       []*huma.Schema{{Ref: p.Ref}, {Type: "null"}},
	}
	return s
}

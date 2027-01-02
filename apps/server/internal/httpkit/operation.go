package httpkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

const (
	defaultBodyLimit int64 = 16 << 10
	// bodyReadTimeout matches ReadTimeout in NewServer.
	bodyReadTimeout = 10 * time.Second
)

// Operation describes a route for the OpenAPI document and sets its limits.
type Operation struct {
	ID          string
	Method      string
	Path        string
	Tag         string
	Summary     string
	Description string
	// Status is the success status, 200 when unset. Returns describes its response.
	Status  int
	Returns string
	// Content replaces the JSON response schema, for binary responses.
	Content map[string]*huma.MediaType
	// NotModified describes a 304 response to a conditional request.
	NotModified string
	// Errors lists the statuses clients should handle. Every operation may also
	// answer other problems.
	Errors []int
	// BodyLimit caps the JSON request body, 16 KiB when unset.
	BodyLimit int64
	// Upload describes a request body that the handler reads itself.
	Upload *huma.RequestBody
	// Cursors names the query parameters that answer invalid_cursor instead of
	// invalid_input, just cursor when unset.
	Cursors []string

	// Hidden keeps the route out of the document.
	Hidden bool
	Before func(huma.Context, func(huma.Context))
}

// Register mounts a typed handler. Path, query and header parameters, and the
// request and response bodies, come from the fields of I and O. Struct tags
// document limits. prepareRequest enforces those of query parameters, except
// pattern. Handlers enforce the others, because they normalize the values first.
// Huma applies a default tag to an explicit zero as well, so use one only where
// zero is invalid.
func Register[I, O any](g Group, op Operation, handler func(context.Context, *I) (*O, error)) {
	if op.Status == 0 {
		op.Status = http.StatusOK
	}
	if op.Cursors == nil {
		op.Cursors = []string{"cursor"}
	}
	if op.BodyLimit == 0 {
		op.BodyLimit = defaultBodyLimit
	}
	failure := &huma.Response{Ref: problemRef}
	responses := map[string]*huma.Response{
		strconv.Itoa(op.Status): {Description: op.Returns, Content: op.Content},
		"default":               failure,
	}
	for _, status := range op.Errors {
		responses[strconv.Itoa(status)] = failure
	}
	if op.NotModified != "" {
		responses[strconv.Itoa(http.StatusNotModified)] = &huma.Response{Description: op.NotModified}
	}
	item := huma.Operation{
		OperationID:        op.ID,
		Method:             op.Method,
		Path:               op.Path,
		Tags:               []string{op.Tag},
		Summary:            op.Summary,
		Description:        op.Description,
		DefaultStatus:      op.Status,
		Responses:          responses,
		Security:           g.security,
		Hidden:             op.Hidden,
		MaxBodyBytes:       op.BodyLimit,
		BodyReadTimeout:    bodyReadTimeout,
		SkipValidateParams: true,
		SkipValidateBody:   true,
		Metadata:           map[string]any{cursorNames: op.Cursors},
	}
	if op.Before != nil {
		item.Middlewares = huma.Middlewares{op.Before}
	}
	huma.Register(g.api, item, handler)

	doc := g.api.OpenAPI()
	if body, ok := reflect.TypeFor[I]().FieldByName("Body"); ok {
		schemas := doc.Components.Schemas
		closeSchema(schemas, schemas.Schema(body.Type, true, ""))
	}
	if op.Upload != nil {
		// Huma would read the body before the handler if it knew about it.
		doc.Paths[op.Path].Post.RequestBody = op.Upload
	}
}

// Envelope is the body of every successful JSON operation.
type Envelope[T any] struct {
	Data T `json:"data"`
}

// Response is a JSON response without extra headers.
type Response[T any] struct {
	Body Envelope[T]
}

// Respond wraps body in an Envelope Response.
func Respond[T any](body T) *Response[T] { return &Response[T]{Body: Envelope[T]{Data: body}} }

// Created is a JSON response that links to the new resource.
type Created[T any] struct {
	Location string `header:"Location" doc:"Path to read the resource."`
	Body     Envelope[T]
}

// NewResource returns a Created response with Location and an Envelope body.
func NewResource[T any](path string, body T) *Created[T] {
	return &Created[T]{Location: path, Body: Envelope[T]{Data: body}}
}

// NoInput and NoContent are for operations without parameters or a response body.
type (
	NoInput   struct{}
	NoContent struct{}
)

// BodyInput is the input of an operation with a JSON body and no parameters.
type BodyInput[T any] struct {
	Body T
}

// BoolFilter preserves the distinction between false and an omitted filter.
type BoolFilter string

func (BoolFilter) Schema(huma.Registry) *huma.Schema { return &huma.Schema{Type: huma.TypeBoolean} }

// OnByDefault is a boolean query parameter that is true when it is absent. Huma
// would replace an explicit false with the value of a default tag.
type OnByDefault string

func (OnByDefault) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeBoolean, Default: true}
}

// On reports whether the flag is enabled (absent or not "false").
func (v OnByDefault) On() bool { return v != "false" }

// Keys of operation settings in the metadata of a huma.Operation.
const (
	cursorNames = "cursors"
)

type requestKey struct{}

// HTTPRequest returns the request a typed handler serves, for what its input
// does not declare, such as the client address.
func HTTPRequest(ctx context.Context) *http.Request {
	return ctx.Value(requestKey{}).(*http.Request)
}

// prepareRequest applies the request rules that all operations share before Huma
// reads the input.
func (s *Spec) prepareRequest(ctx huma.Context, next func(huma.Context)) {
	r, w := humachi.Unwrap(ctx)
	w.Header().Set("Cache-Control", "no-store")
	op := ctx.Operation()

	if err := checkQuery(s.config.Components.Schemas, r.URL.RawQuery, op); err != nil {
		err.Write(w)
		return
	}
	// Huma reads "?query" as the text "true" but "?query=" as empty text.
	r.URL.RawQuery = r.URL.Query().Encode()
	if op.RequestBody != nil && op.RequestBody.Content["application/json"] != nil {
		// Clients such as curl may omit or mislabel the type of a JSON body.
		r.Header.Set("Content-Type", "application/json")
	}
	next(huma.WithValue(ctx, requestKey{}, r))
}

// checkQuery enforces the limits that query parameters document. Huma would
// accept repeated parameters, empty numbers and other spellings of a boolean.
func checkQuery(schemas huma.Registry, raw string, op *huma.Operation) *Problem {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return Invalid(FieldErrors{"query": "invalid"})
	}
	fields := FieldErrors{}
	cursors, _ := op.Metadata[cursorNames].([]string)
	validCursor := true
	for _, p := range op.Parameters {
		given, ok := values[p.Name]
		if p.In != "query" || !ok {
			continue
		}
		delete(values, p.Name)
		s := p.Schema
		if s.Ref != "" {
			s = schemas.SchemaFromRef(s.Ref)
		}
		reason := "invalid"
		if len(given) == 1 {
			reason = checkQueryValue(s, given[0])
		}
		switch {
		case reason == "":
		case slices.Contains(cursors, p.Name):
			validCursor = false
		default:
			fields[p.Name] = reason
		}
	}
	for key := range values {
		fields[key] = "unknown"
	}
	switch {
	case len(fields) > 0:
		return Invalid(fields)
	case !validCursor:
		return FailureInvalidCursor.Problem()
	}
	return nil
}

// checkQueryValue returns why v breaks the limits in s, or "" if it does not.
// The handler checks a value with a pattern; only text may be empty.
func checkQueryValue(s *huma.Schema, v string) string {
	valid := v != ""
	switch {
	case s.Type == huma.TypeInteger:
		n, err := strconv.ParseInt(v, 10, 64)
		valid = err == nil && (s.Minimum == nil || float64(n) >= *s.Minimum) && (s.Maximum == nil || float64(n) <= *s.Maximum)
	case s.Type == huma.TypeBoolean:
		valid = v == "true" || v == "false"
	case len(s.Enum) > 0:
		valid = slices.Contains(s.Enum, any(v))
	case s.Pattern == "":
		if s.MaxLength != nil && utf8.RuneCountInString(strings.TrimSpace(v)) > *s.MaxLength {
			return "max"
		}
		valid = true
	}
	if !valid {
		return "invalid"
	}
	return ""
}

var errJSONBody = errors.New("want a single JSON object")

// jsonFormat rejects unknown fields, null and trailing data in request bodies.
var jsonFormat = huma.Format{
	Marshal: func(w io.Writer, v any) error { return json.NewEncoder(w).Encode(v) },
	Unmarshal: func(data []byte, v any) error {
		switch text := bytes.TrimSpace(data); {
		case len(text) == 0 && reflect.TypeOf(v).Elem().Kind() == reflect.Pointer:
			return nil // An optional body may be blank.
		case bytes.Equal(text, []byte("null")):
			return errJSONBody
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v); err != nil {
			return err
		}
		if dec.Decode(new(any)) != io.EOF {
			return errJSONBody
		}
		return nil
	},
}

// Huma reports the errors it finds itself through these package variables.
func init() {
	huma.DefaultArrayNullable = false
	huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
		return inputProblem(status, msg, errs)
	}
	huma.NewErrorWithContext = func(_ huma.Context, status int, msg string, errs ...error) huma.StatusError {
		return inputProblem(status, msg, errs)
	}
}

// unreadableBody is Huma's message when the client breaks off or garbles a body.
// Huma answers 500 for it, like for a failure of the server.
const unreadableBody = "cannot read request body"

// inputProblem turns an error Huma found while reading a request into the
// problem that Mobius answers.
func inputProblem(status int, msg string, errs []error) *Problem {
	switch {
	case status == http.StatusRequestEntityTooLarge:
		return NewProblem(status, "body_too_large")
	case msg == unreadableBody:
		return Invalid(FieldErrors{"body": "invalid"})
	case status >= http.StatusInternalServerError:
		return FailureInternalError.Problem()
	}
	fields := FieldErrors{}
	for _, err := range errs {
		name := "body"
		if detail, ok := errors.AsType[*huma.ErrorDetail](err); ok {
			if _, param, found := strings.Cut(detail.Location, "."); found {
				name = param
			}
		}
		fields[name] = "invalid"
	}
	if len(fields) == 0 {
		fields["body"] = "invalid"
	}
	return Invalid(fields)
}

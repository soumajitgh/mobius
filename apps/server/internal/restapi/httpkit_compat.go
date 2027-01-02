package restapi

import (
	"context"
	"net/http"
	"reflect"

	"github.com/coder/websocket"
	"github.com/danielgtaylor/huma/v2"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"go.uber.org/zap"
)

const (
	schemaPrefix = httpkit.SchemaPrefix
	problemRef   = httpkit.ProblemRef
)

type (
	Spec             = httpkit.Spec
	Group            = httpkit.Group
	operation        = httpkit.Operation
	Envelope[T any]  = httpkit.Envelope[T]
	response[T any]  = httpkit.Response[T]
	created[T any]   = httpkit.Created[T]
	noInput          = httpkit.NoInput
	noContent        = httpkit.NoContent
	bodyInput[T any] = httpkit.BodyInput[T]
	boolFilter       = httpkit.BoolFilter
	onByDefault      = httpkit.OnByDefault
	RetryHeader      = httpkit.RetryHeader
	Problem          = httpkit.Problem
	fieldErrors      = httpkit.FieldErrors
	pageKey          = httpkit.PageKey
	pageOrder        = httpkit.PageOrder
	pageRequest      = httpkit.PageRequest
)

type failure struct {
	f httpkit.Failure
}

func (f failure) problem() *Problem { return f.f.Problem() }

func NewSpec() *Spec {
	s := httpkit.NewSpec()
	s.RegisterWebSocket("/api/v1/system/stream",
		[]reflect.Type{reflect.TypeFor[SystemEvent](), reflect.TypeFor[SystemStartedEvent]()}, nil)
	s.RegisterWebSocket(sessionsPath+"/{sessionId}/stream",
		[]reflect.Type{reflect.TypeFor[SessionStreamFrame]()}, nil)
	s.RegisterWebSocket(sessionsPath+"/{sessionId}/browser/stream",
		[]reflect.Type{reflect.TypeFor[BrowserStreamFrame]()},
		[]reflect.Type{reflect.TypeFor[BrowserStreamMessage]()})
	return s
}

func NewServer(handler http.Handler, logger *zap.SugaredLogger) *http.Server {
	return httpkit.NewServer(handler, logger)
}

func register[I, O any](g Group, op operation, handler func(context.Context, *I) (*O, error)) {
	httpkit.Register(g, op, handler)
}

func respond[T any](body T) *response[T] { return httpkit.Respond(body) }

func newResource[T any](path string, body T) *created[T] { return httpkit.NewResource(path, body) }

func retriable[I, O any](handle func(context.Context, *I) (*O, error)) func(context.Context, *I) (*O, error) {
	return httpkit.Retriable(handle)
}

func httpRequest(ctx context.Context) *http.Request { return httpkit.HTTPRequest(ctx) }

func problem(status int, code string) *Problem { return httpkit.NewProblem(status, code) }

func invalid(fields fieldErrors) *Problem { return httpkit.Invalid(fields) }

func WriteProblem(w http.ResponseWriter, status int, code string) {
	httpkit.WriteProblem(w, status, code)
}

func writeProblem(w http.ResponseWriter, p *Problem) { p.Write(w) }

func acceptSocket(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return httpkit.AcceptSocket(w, r)
}

func readPage(order pageOrder, cursor string, limit int) (pageRequest, error) {
	return httpkit.ReadPage(order, cursor, limit)
}

func paginate[T any](items []T, key func(T) pageKey, page pageRequest) ([]T, *string) {
	return httpkit.Paginate(items, key, page)
}

func enumSchema[T ~string](values []T) *huma.Schema { return httpkit.EnumSchema(values) }

func namedSchema(r huma.Registry, name string, s *huma.Schema) *huma.Schema {
	return httpkit.NamedSchema(r, name, s)
}

func nullableRef(s *huma.Schema, property string) *huma.Schema {
	return httpkit.NullableRef(s, property)
}

func trimmed(s *string) string     { return httpkit.Trimmed(s) }
func trimmedPtr(s *string) *string { return httpkit.TrimmedPtr(s) }

var (
	failureAttachmentTooLarge         = failure{httpkit.FailureAttachmentTooLarge}
	failureAuthCodeNotExpected        = failure{httpkit.FailureAuthCodeNotExpected}
	failureAuthSessionBusy            = failure{httpkit.FailureAuthSessionBusy}
	failureGitConnectionRejected      = failure{httpkit.FailureGitConnectionRejected}
	failureGitConnectionRequired      = failure{httpkit.FailureGitConnectionRequired}
	failureGitMissingScopes           = failure{httpkit.FailureGitMissingScopes}
	failureGitProviderNotConnected    = failure{httpkit.FailureGitProviderNotConnected}
	failureGitProviderUnavailable     = failure{httpkit.FailureGitProviderUnavailable}
	failureGitTokenRejected           = failure{httpkit.FailureGitTokenRejected}
	failureGitTokenTypeUnsupported    = failure{httpkit.FailureGitTokenTypeUnsupported}
	failureHarnessNoPreviousVersion   = failure{httpkit.FailureHarnessNoPreviousVersion}
	failureHarnessUpdateInProgress    = failure{httpkit.FailureHarnessUpdateInProgress}
	failureIdempotencyConflict        = failure{httpkit.FailureIdempotencyConflict}
	failureInternalError              = failure{httpkit.FailureInternalError}
	failureInvalidCredentials         = failure{httpkit.FailureInvalidCredentials}
	failureInvalidCursor              = failure{httpkit.FailureInvalidCursor}
	failureInvalidInput               = failure{httpkit.FailureInvalidInput}
	failureLocalServerOnly            = failure{httpkit.FailureLocalServerOnly}
	failureMessageTooLarge            = failure{httpkit.FailureMessageTooLarge}
	failureMetricsUnavailable         = failure{httpkit.FailureMetricsUnavailable}
	failureNotFound                   = failure{httpkit.FailureNotFound}
	failureNotReady                   = failure{httpkit.FailureNotReady}
	failurePermissionAlreadyResolved  = failure{httpkit.FailurePermissionAlreadyResolved}
	failureProfileRequired            = failure{httpkit.FailureProfileRequired}
	failureProviderConnectionActive   = failure{httpkit.FailureProviderConnectionActive}
	failureProviderConnectionConflict = failure{httpkit.FailureProviderConnectionConflict}
	failureProviderConnectionInUse    = failure{httpkit.FailureProviderConnectionInUse}
	failureProviderConnectionManaged  = failure{httpkit.FailureProviderConnectionManaged}
	failureProviderKeyRejected        = failure{httpkit.FailureProviderKeyRejected}
	failureProviderRevokeFailed       = failure{httpkit.FailureProviderRevokeFailed}
	failureProviderSignoutFailed      = failure{httpkit.FailureProviderSignoutFailed}
	failureProviderUnavailable        = failure{httpkit.FailureProviderUnavailable}
	failureSessionBusy                = failure{httpkit.FailureSessionBusy}
	failureSessionNotReady            = failure{httpkit.FailureSessionNotReady}
	failureStreamReset                = failure{httpkit.FailureStreamReset}
	failureTaskQueueFull              = failure{httpkit.FailureTaskQueueFull}
	failureUnavailable                = failure{httpkit.FailureUnavailable}
	failureUnsupportedCapability      = failure{httpkit.FailureUnsupportedCapability}
	failureUnsupportedMediaType       = failure{httpkit.FailureUnsupportedMediaType}
)

// Package rest registers typed HTTP operations, describes them as OpenAPI and
// holds the request and response rules that every feature API shares.
package rest

import "github.com/danielgtaylor/huma/v2"

// Features declare their path parameters in exported structs, because Huma only
// reads embedded structs whose type is exported.

// BodyInput is the input of an operation with a JSON body and no parameters.
type BodyInput[T any] struct {
	Body T
}

// OnByDefault is a boolean query parameter that is true when it is absent. Huma
// would replace an explicit false with the value of a default tag.
type OnByDefault string

func (OnByDefault) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeBoolean, Default: true}
}

// On reports whether the parameter is absent or true.
func (v OnByDefault) On() bool { return v != "false" }

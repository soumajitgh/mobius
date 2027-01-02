package restapi

import "github.com/danielgtaylor/huma/v2"

// bodyInput is the input of an operation with a JSON body and no parameters.
type bodyInput[T any] struct {
	Body T
}

// boolFilter preserves the distinction between false and an omitted filter.
type boolFilter string

func (boolFilter) Schema(huma.Registry) *huma.Schema { return &huma.Schema{Type: huma.TypeBoolean} }

// onByDefault is a boolean query parameter that is true when it is absent. Huma
// would replace an explicit false with the value of a default tag.
type onByDefault string

func (onByDefault) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeBoolean, Default: true}
}

func (v onByDefault) on() bool { return v != "false" }

// The path types hold path parameters. Huma only reads embedded structs whose
// type is exported.
type SessionPath struct {
	SessionID string `path:"sessionId" pattern:"^[0-9a-z]{12}$" doc:"12-character session ID."`
}

type AttachmentPath struct {
	SessionID    string `path:"sessionId" pattern:"^[0-9a-z]{12}$" doc:"12-character session ID."`
	AttachmentID string `path:"attachmentId" pattern:"^[0-9a-z]{12}$" doc:"12-character attachment ID."`
}

type PermissionPath struct {
	SessionID string `path:"sessionId" pattern:"^[0-9a-z]{12}$" doc:"12-character session ID."`
	ItemID    string `path:"permissionId" minLength:"1" maxLength:"200" doc:"Item ID of the pending permission request event."`
}

type TaskPath struct {
	TaskID string `path:"taskId" pattern:"^[0-9a-z]{12}$" doc:"12-character task ID."`
}

type ProjectPath struct {
	ProjectID string `path:"projectId" pattern:"^[0-9a-z]{12}$" doc:"12-character project ID."`
}

type AuthSessionPath struct {
	SessionID string `path:"sessionId" format:"uuid" doc:"UUID of the connected device session."`
}

type HarnessPath struct {
	Kind SessionHarness `path:"harnessId" doc:"Harness identifier."`
}

type LLMProfilePath struct {
	ProfileID string `path:"profileId" pattern:"^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$" doc:"LLM profile or discovered model choice ID."`
}

type ProviderPath struct {
	Provider string `path:"providerId" pattern:"^[a-z0-9_-]{1,32}$" doc:"Provider ID from the catalog."`
}

type ProviderConnectionPath struct {
	Provider     string `path:"providerId" pattern:"^[a-z0-9_-]{1,32}$" doc:"Provider ID from the catalog."`
	ConnectionID string `path:"connectionId" doc:"Connection identifier."`
}

type LLMAuthSessionPath struct {
	Provider  string `path:"providerId" pattern:"^[a-z0-9_-]{1,32}$" doc:"Provider ID from the catalog."`
	SessionID string `path:"sessionId" doc:"Auth session identifier."`
}

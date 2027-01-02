package httpapi

import (
	"encoding/json"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type ProjectPath struct {
	ProjectID string `path:"projectId" pattern:"^[0-9a-z]{12}$" doc:"12-character project ID."`
}

// OptionalGitConnection distinguishes an omitted selection from explicit anonymous access.
type OptionalGitConnection struct {
	Set bool
	ID  *string
}

func (v *OptionalGitConnection) UnmarshalJSON(raw []byte) error {
	v.Set = true
	return json.Unmarshal(raw, &v.ID)
}
func (OptionalGitConnection) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeString, Nullable: true}
}

type Project struct {
	GitConnectionID   *string    `json:"git_connection_id" doc:"Git connection used for new sessions, or null for anonymous access."`
	CreatedAt         time.Time  `json:"created_at"`
	DefaultBranch     string     `json:"default_branch" doc:"Branch sessions start from; empty for the repository's default branch."`
	Description       string     `json:"description"`
	Id                string     `json:"id" doc:"12-character project ID."`
	LastActivityAt    *time.Time `json:"last_activity_at" doc:"When any of the project's sessions last changed; null when it has none."`
	Name              string     `json:"name"`
	RepositoryUrl     string     `json:"repository_url" doc:"HTTPS Git remote that sessions clone; empty for a project without a repository."`
	SandboxImage      string     `json:"sandbox_image" doc:"Name of the sandbox image the project's sessions run, from GET /api/v1/sandboxes/images; empty for the Mobius base image."`
	SessionCount      int        `json:"session_count" minimum:"0" doc:"Number of sessions in the project."`
	SetupInstructions string     `json:"setup_instructions" doc:"Instructions the agent follows to set up the workspace."`
	Starred           bool       `json:"starred" doc:"True when the project is pinned to the top of project lists."`
	UpdatedAt         time.Time  `json:"updated_at"`
}

type ProjectList struct {
	NextCursor *string   `json:"next_cursor" doc:"Cursor for the next page; null on the last page."`
	Projects   []Project `json:"items"`
}

type CreateProjectInput struct {
	GitConnectionID   OptionalGitConnection `json:"git_connection_id,omitempty" required:"false" nullable:"true" doc:"Connection ID for the repository host. Send null to use anonymous access."`
	DefaultBranch     *string               `json:"default_branch,omitempty" maxLength:"255" example:"main"`
	Description       *string               `json:"description,omitempty" maxLength:"2000" example:"Example project"`
	Name              *string               `json:"name,omitempty" maxLength:"200" example:"Hello World" doc:"Defaults to the repository name from repository_url. Required without one."`
	RepositoryUrl     *string               `json:"repository_url,omitempty" maxLength:"2048" example:"https://github.com/octocat/Hello-World" doc:"Credential-free HTTPS Git remote, such as a clone_url from the repository search."`
	SandboxImage      *string               `json:"sandbox_image,omitempty" maxLength:"63" doc:"Name of a sandbox image from GET /api/v1/sandboxes/images. Omit it, or send an empty string, for the Mobius base image."`
	SetupInstructions *string               `json:"setup_instructions,omitempty" maxLength:"8000" example:"Run npm install before the tests."`
}

type UpdateProjectInput struct {
	GitConnectionID   OptionalGitConnection `json:"git_connection_id,omitempty" required:"false" nullable:"true" doc:"Connection ID for the repository host. Send null to use anonymous access."`
	DefaultBranch     *string               `json:"default_branch,omitempty" maxLength:"255" example:"main"`
	Description       *string               `json:"description,omitempty" maxLength:"2000" example:"Example project"`
	Name              *string               `json:"name,omitempty" minLength:"1" maxLength:"200" example:"Hello World"`
	RepositoryUrl     *string               `json:"repository_url,omitempty" maxLength:"2048" example:"https://github.com/octocat/Hello-World"`
	SandboxImage      *string               `json:"sandbox_image,omitempty" maxLength:"63" doc:"Name of a sandbox image from GET /api/v1/sandboxes/images, or an empty string for the Mobius base image."`
	SetupInstructions *string               `json:"setup_instructions,omitempty" maxLength:"8000" example:"Run npm install before the tests."`
	Starred           *bool                 `json:"starred,omitempty" example:"true" doc:"Stars or unstars the project."`
}

type SandboxImage struct {
	Available bool   `json:"available" doc:"True when the image is on the server's Docker host and built from the Mobius base image."`
	Name      string `json:"name" doc:"Name a project sets as sandbox_image."`
	Reference string `json:"reference" doc:"Docker image reference the server runs for this name."`
}

type SandboxImageList struct {
	Images []SandboxImage `json:"items" doc:"Configured sandbox images, ordered by name."`
}

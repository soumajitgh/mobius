// Package project manages persistent Mobius projects and their workspaces.
package project

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
)

type Project struct {
	ID                string
	Name              string
	Description       string
	RepositoryURL     string
	GitConnectionID   string
	DefaultBranch     string
	SetupInstructions string
	// SandboxImage names the sandbox image the project's sessions run, as the
	// server's configuration lists it; empty for the Mobius base image.
	SandboxImage string
	// StarredAt is when the project was starred; zero when it is not.
	StarredAt time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Starred reports whether the project is pinned to the top of lists.
func (p Project) Starred() bool { return !p.StarredAt.IsZero() }

type CreateRequest struct {
	Name              string
	Description       string
	RepositoryURL     string
	GitConnectionID   string
	DefaultBranch     string
	SetupInstructions string
	SandboxImage      string
}

// UpdateRequest changes only the fields supplied. Empty strings clear optional fields.
type UpdateRequest struct {
	Starred           *bool
	Name              *string
	Description       *string
	RepositoryURL     *string
	GitConnectionID   *string
	ExpectedGit       *Project
	DefaultBranch     *string
	SetupInstructions *string
	SandboxImage      *string
}

type Manager interface {
	Create(context.Context, CreateRequest) (*Project, error)
	Get(context.Context, string) (*Project, error)
	List(context.Context) ([]Project, error)
	Update(context.Context, string, UpdateRequest) error
	// SetStarred stars or unstars a project without changing updated_at.
	SetStarred(ctx context.Context, id string, starred bool) error
	// Delete removes the project from the registry's active view and retains its workspace.
	Delete(context.Context, string) error
}

func validID(id string) bool { return nanoid.Valid(id) }

func checkID(id string) error {
	if !validID(id) {
		return fmt.Errorf("%w: project ID must be a 12-character nano ID", ErrInvalid)
	}
	return nil
}

func (p *Project) validate() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || strings.ContainsFunc(p.Name, unicode.IsControl) {
		return &FieldError{Field: FieldName, Reason: "name must be nonblank and contain no control characters"}
	}
	if p.RepositoryURL != "" && !validRemote(p.RepositoryURL) {
		return &FieldError{Field: FieldRepositoryURL, Reason: "repository URL must be a remote Git address"}
	}
	if p.DefaultBranch != "" && !validBranch(p.DefaultBranch) {
		return &FieldError{Field: FieldDefaultBranch, Reason: "invalid Git branch name"}
	}
	return nil
}

var scpRemote = regexp.MustCompile(`^(?:[a-zA-Z0-9._-]+@)?(?:[a-zA-Z0-9][a-zA-Z0-9.-]*|\[[a-fA-F0-9:]+\]):[^:].*$`)

func validRemote(raw string) bool {
	if strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	if !strings.Contains(raw, "://") {
		return scpRemote.MatchString(raw)
	}
	remote, err := url.Parse(raw)
	if err != nil || remote.Hostname() == "" || remote.Path == "" || remote.Path == "/" {
		return false
	}
	if remote.RawQuery != "" || remote.Fragment != "" || (remote.User != nil && remote.Scheme != "ssh") {
		return false
	}
	if remote.User != nil {
		if _, ok := remote.User.Password(); ok {
			return false
		}
	}
	switch remote.Scheme {
	case "http", "https", "ssh", "git":
		return true
	default:
		return false
	}
}

func validBranch(branch string) bool {
	if branch == "HEAD" || branch == "@" || strings.HasPrefix(branch, "-") ||
		strings.HasSuffix(branch, ".") || strings.Contains(branch, "..") ||
		strings.Contains(branch, "@{") || strings.ContainsAny(branch, " ~^:?*[\\") ||
		strings.ContainsFunc(branch, unicode.IsControl) {
		return false
	}
	for _, component := range strings.Split(branch, "/") {
		if component == "" || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

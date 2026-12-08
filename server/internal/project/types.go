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

	"github.com/google/uuid"
)

type Project struct {
	ID                string
	Name              string
	Description       string
	RepositoryURL     string
	DefaultBranch     string
	SetupInstructions string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type CreateRequest struct {
	Name              string
	Description       string
	RepositoryURL     string
	DefaultBranch     string
	SetupInstructions string
}

// UpdateRequest changes only the fields supplied. Empty strings clear optional fields.
type UpdateRequest struct {
	Name              *string
	Description       *string
	RepositoryURL     *string
	DefaultBranch     *string
	SetupInstructions *string
}

type Manager interface {
	Create(context.Context, CreateRequest) (*Project, error)
	Get(context.Context, string) (*Project, error)
	List(context.Context) ([]Project, error)
	Update(context.Context, string, UpdateRequest) error
	// Delete removes the project from the registry's active view and retains its workspace.
	Delete(context.Context, string) error
}

func validID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed != uuid.Nil && parsed.String() == id
}

func checkID(id string) error {
	if !validID(id) {
		return fmt.Errorf("%w: project ID must be a canonical UUID", ErrInvalid)
	}
	return nil
}

func (p *Project) validate() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || strings.ContainsFunc(p.Name, unicode.IsControl) {
		return fmt.Errorf("%w: name must be nonblank and contain no control characters", ErrInvalid)
	}
	if p.RepositoryURL != "" && !validRemote(p.RepositoryURL) {
		return fmt.Errorf("%w: repository URL must be a remote Git address", ErrInvalid)
	}
	if p.DefaultBranch != "" && !validBranch(p.DefaultBranch) {
		return fmt.Errorf("%w: invalid Git branch name", ErrInvalid)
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

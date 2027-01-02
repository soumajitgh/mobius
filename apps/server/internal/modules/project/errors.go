package project

import "errors"

var (
	ErrGitChanged      = errors.New("project Git selection changed")
	ErrInvalid         = errors.New("invalid project request")
	ErrNotFound        = errors.New("project not found")
	ErrUnsafeWorkspace = errors.New("unsafe project workspace")
)

// Project fields a FieldError can name.
const (
	FieldName          = "name"
	FieldRepositoryURL = "repository_url"
	FieldDefaultBranch = "default_branch"
)

// FieldError reports a project field that failed validation. It matches
// ErrInvalid.
type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string { return ErrInvalid.Error() + ": " + e.Reason }

func (e *FieldError) Is(target error) bool { return target == ErrInvalid }

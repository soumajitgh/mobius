package project

import "errors"

var (
	ErrInvalid         = errors.New("invalid project request")
	ErrNotFound        = errors.New("project not found")
	ErrUnsafeWorkspace = errors.New("unsafe project workspace")
)

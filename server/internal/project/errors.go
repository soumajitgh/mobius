package project

import "errors"

var (
	ErrInvalid             = errors.New("invalid project request")
	ErrNotFound            = errors.New("project not found")
	ErrEnvironmentNotReady = errors.New("environment has no ready version with a validated image")
	ErrUnsafeWorkspace     = errors.New("unsafe project workspace")
)

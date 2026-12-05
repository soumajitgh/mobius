package sandbox

import "errors"

var (
	ErrNotFound        = errors.New("sandbox not found")
	ErrAlreadyExists   = errors.New("already exists")
	ErrInvalidSpec     = errors.New("invalid sandbox specification")
	ErrInvalidState    = errors.New("invalid sandbox state")
	ErrUnavailable     = errors.New("sandbox provider unavailable")
	ErrUnsupported     = errors.New("unsupported sandbox operation")
	ErrPolicyViolation = errors.New("sandbox policy violation")
	ErrConflict        = errors.New("sandbox conflict")
	ErrCreateRejected  = errors.New("sandbox creation rejected before a runtime was created")
)

// Package sessionerr defines the failures shared by task dispatch and session execution.
package sessionerr

import "errors"

var (
	ErrInvalid         = errors.New("invalid session request")
	ErrBusy            = errors.New("session is busy")
	ErrProfileRequired = errors.New("choose a model before sending a message")
	ErrNotReady        = errors.New("session is not ready")
	ErrNotFound        = errors.New("session not found")
)

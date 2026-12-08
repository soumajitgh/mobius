package sandbox

import "errors"

var (
	ErrNotFound      = errors.New("sandbox not found")
	ErrUnprovisioned = errors.New("sandbox has no project image")
	ErrNotRunning    = errors.New("sandbox is not running")
)

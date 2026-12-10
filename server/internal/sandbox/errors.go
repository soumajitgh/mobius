package sandbox

import "errors"

var (
	ErrNotRunning = errors.New("sandbox is not running")
	// ErrNoBaseImage reports that the Mobius base image is not built or pulled.
	ErrNoBaseImage = errors.New("sandbox base image " + BaseImageTag + " is missing")
)

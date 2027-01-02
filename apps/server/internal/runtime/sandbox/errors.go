package sandbox

import "errors"

var (
	ErrNotRunning = errors.New("sandbox is not running")
	// ErrNoBaseImage reports that the Mobius base image is not built or pulled.
	ErrNoBaseImage = errors.New("sandbox base image " + BaseImageTag + " is missing")
	// ErrInvalidWorkspace reports an invalid project or session workspace path.
	ErrInvalidWorkspace = errors.New("invalid workspace")
	// ErrProjectNotFound reports a project that does not exist or was deleted.
	ErrProjectNotFound = errors.New("project not found")
)

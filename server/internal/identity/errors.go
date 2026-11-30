package identity

import "errors"

var ErrDenied = errors.New("invalid_credentials")
var ErrConflict = errors.New("conflict")
var ErrMissing = errors.New("not_found")
var ErrReuse = errors.New("refresh_reuse")

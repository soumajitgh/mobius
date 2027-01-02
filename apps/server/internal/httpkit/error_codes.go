package httpkit

import "net/http"

// Failure defines a public error code and HTTP status together. Each call to
// Problem returns a new instance so validation details never cross requests.
type Failure struct {
	Status int
	Code   string
}

func (f Failure) Problem() *Problem { return NewProblem(f.Status, f.Code) }

var (
	FailureAttachmentTooLarge         = Failure{http.StatusRequestEntityTooLarge, "attachment_too_large"}
	FailureAuthCodeNotExpected        = Failure{http.StatusConflict, "auth_code_not_expected"}
	FailureAuthSessionBusy            = Failure{http.StatusConflict, "auth_session_busy"}
	FailureGitConnectionRejected      = Failure{http.StatusConflict, "git_connection_rejected"}
	FailureGitConnectionRequired      = Failure{http.StatusConflict, "git_connection_required"}
	FailureGitMissingScopes           = Failure{http.StatusUnprocessableEntity, "git_missing_scopes"}
	FailureGitProviderNotConnected    = Failure{http.StatusConflict, "git_provider_not_connected"}
	FailureGitProviderUnavailable     = Failure{http.StatusBadGateway, "git_provider_unavailable"}
	FailureGitTokenRejected           = Failure{http.StatusUnprocessableEntity, "git_token_rejected"}
	FailureGitTokenTypeUnsupported    = Failure{http.StatusUnprocessableEntity, "git_token_type_unsupported"}
	FailureHarnessNoPreviousVersion   = Failure{http.StatusConflict, "harness_no_previous_version"}
	FailureHarnessUpdateInProgress    = Failure{http.StatusConflict, "harness_update_in_progress"}
	FailureIdempotencyConflict        = Failure{http.StatusConflict, "idempotency_conflict"}
	FailureInternalError              = Failure{http.StatusInternalServerError, "internal_error"}
	FailureInvalidCredentials         = Failure{http.StatusUnauthorized, "invalid_credentials"}
	FailureInvalidCursor              = Failure{http.StatusBadRequest, "invalid_cursor"}
	FailureInvalidInput               = Failure{http.StatusBadRequest, "invalid_input"}
	FailureLocalServerOnly            = Failure{http.StatusForbidden, "local_server_only"}
	FailureMessageTooLarge            = Failure{http.StatusRequestEntityTooLarge, "message_too_large"}
	FailureMetricsUnavailable         = Failure{http.StatusServiceUnavailable, "metrics_unavailable"}
	FailureNotFound                   = Failure{http.StatusNotFound, "not_found"}
	FailureNotReady                   = Failure{http.StatusServiceUnavailable, "not_ready"}
	FailurePermissionAlreadyResolved  = Failure{http.StatusConflict, "permission_already_resolved"}
	FailureProfileRequired            = Failure{http.StatusConflict, "profile_required"}
	FailureProviderConnectionActive   = Failure{http.StatusConflict, "provider_connection_active"}
	FailureProviderConnectionConflict = Failure{http.StatusConflict, "provider_connection_conflict"}
	FailureProviderConnectionInUse    = Failure{http.StatusConflict, "provider_connection_in_use"}
	FailureProviderConnectionManaged  = Failure{http.StatusConflict, "provider_connection_managed"}
	FailureProviderKeyRejected        = Failure{http.StatusUnprocessableEntity, "provider_key_rejected"}
	FailureProviderRevokeFailed       = Failure{http.StatusBadGateway, "provider_revoke_failed"}
	FailureProviderSignoutFailed      = Failure{http.StatusBadGateway, "provider_signout_failed"}
	FailureProviderUnavailable        = Failure{http.StatusBadGateway, "provider_unavailable"}
	FailureSessionBusy                = Failure{http.StatusConflict, "session_busy"}
	FailureSessionNotReady            = Failure{http.StatusServiceUnavailable, "session_not_ready"}
	FailureStreamReset                = Failure{http.StatusConflict, "stream_reset"}
	FailureTaskQueueFull              = Failure{http.StatusConflict, "task_queue_full"}
	FailureUnavailable                = Failure{http.StatusServiceUnavailable, "unavailable"}
	FailureUnsupportedCapability      = Failure{http.StatusUnprocessableEntity, "unsupported_capability"}
	FailureUnsupportedMediaType       = Failure{http.StatusUnsupportedMediaType, "unsupported_media_type"}
)

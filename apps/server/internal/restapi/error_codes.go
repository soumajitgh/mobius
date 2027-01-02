package restapi

import "net/http"

// A failure defines the public code and HTTP status together. Each call
// returns a new problem so validation details never cross requests.
type failure struct {
	status int
	code   string
}

func (f failure) problem() *Problem { return problem(f.status, f.code) }

var (
	failureAttachmentTooLarge         = failure{http.StatusRequestEntityTooLarge, "attachment_too_large"}
	failureAuthCodeNotExpected        = failure{http.StatusConflict, "auth_code_not_expected"}
	failureAuthSessionBusy            = failure{http.StatusConflict, "auth_session_busy"}
	failureGitConnectionRejected      = failure{http.StatusConflict, "git_connection_rejected"}
	failureGitConnectionRequired      = failure{http.StatusConflict, "git_connection_required"}
	failureGitMissingScopes           = failure{http.StatusUnprocessableEntity, "git_missing_scopes"}
	failureGitProviderNotConnected    = failure{http.StatusConflict, "git_provider_not_connected"}
	failureGitProviderUnavailable     = failure{http.StatusBadGateway, "git_provider_unavailable"}
	failureGitTokenRejected           = failure{http.StatusUnprocessableEntity, "git_token_rejected"}
	failureGitTokenTypeUnsupported    = failure{http.StatusUnprocessableEntity, "git_token_type_unsupported"}
	failureHarnessNoPreviousVersion   = failure{http.StatusConflict, "harness_no_previous_version"}
	failureHarnessUpdateInProgress    = failure{http.StatusConflict, "harness_update_in_progress"}
	failureIdempotencyConflict        = failure{http.StatusConflict, "idempotency_conflict"}
	failureInternalError              = failure{http.StatusInternalServerError, "internal_error"}
	failureInvalidCredentials         = failure{http.StatusUnauthorized, "invalid_credentials"}
	failureInvalidCursor              = failure{http.StatusBadRequest, "invalid_cursor"}
	failureInvalidInput               = failure{http.StatusBadRequest, "invalid_input"}
	failureLocalServerOnly            = failure{http.StatusForbidden, "local_server_only"}
	failureMessageTooLarge            = failure{http.StatusRequestEntityTooLarge, "message_too_large"}
	failureMetricsUnavailable         = failure{http.StatusServiceUnavailable, "metrics_unavailable"}
	failureNotFound                   = failure{http.StatusNotFound, "not_found"}
	failureNotReady                   = failure{http.StatusServiceUnavailable, "not_ready"}
	failurePermissionAlreadyResolved  = failure{http.StatusConflict, "permission_already_resolved"}
	failureProfileRequired            = failure{http.StatusConflict, "profile_required"}
	failureProviderConnectionActive   = failure{http.StatusConflict, "provider_connection_active"}
	failureProviderConnectionConflict = failure{http.StatusConflict, "provider_connection_conflict"}
	failureProviderConnectionInUse    = failure{http.StatusConflict, "provider_connection_in_use"}
	failureProviderConnectionManaged  = failure{http.StatusConflict, "provider_connection_managed"}
	failureProviderKeyRejected        = failure{http.StatusUnprocessableEntity, "provider_key_rejected"}
	failureProviderRevokeFailed       = failure{http.StatusBadGateway, "provider_revoke_failed"}
	failureProviderSignoutFailed      = failure{http.StatusBadGateway, "provider_signout_failed"}
	failureProviderUnavailable        = failure{http.StatusBadGateway, "provider_unavailable"}
	failureSessionBusy                = failure{http.StatusConflict, "session_busy"}
	failureSessionNotReady            = failure{http.StatusServiceUnavailable, "session_not_ready"}
	failureStreamReset                = failure{http.StatusConflict, "stream_reset"}
	failureTaskQueueFull              = failure{http.StatusConflict, "task_queue_full"}
	failureUnavailable                = failure{http.StatusServiceUnavailable, "unavailable"}
	failureUnsupportedCapability      = failure{http.StatusUnprocessableEntity, "unsupported_capability"}
	failureUnsupportedMediaType       = failure{http.StatusUnsupportedMediaType, "unsupported_media_type"}
)

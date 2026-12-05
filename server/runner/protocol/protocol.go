// Package protocol defines the private HTTP contract between Mobius and a Runner.
package protocol

const (
	BasePath          = "/internal/v1"
	HealthPath        = BasePath + "/health"
	ReadyPath         = BasePath + "/ready"
	InfoPath          = BasePath + "/info"
	APIVersion        = "v1"
	RunnerVersion     = "0.1.0"
	DefaultPort       = 8081
	ManagedStorageEnv = "MOBIUS_RUNNER_CHECK_STORAGE"

	Healthy  = "healthy"
	Ready    = "ready"
	NotReady = "not_ready"

	BadRequest       = "BAD_REQUEST"
	Unauthorized     = "UNAUTHORIZED"
	NotFound         = "NOT_FOUND"
	MethodNotAllowed = "METHOD_NOT_ALLOWED"
	InternalError    = "INTERNAL_ERROR"
	CodeNotReady     = "NOT_READY"
)

type Status struct {
	Status string `json:"status"`
}

type Info struct {
	SandboxID      string `json:"sandbox_id"`
	Generation     int64  `json:"generation"`
	RunnerVersion  string `json:"runner_version"`
	APIVersion     string `json:"api_version"`
	ManagedStorage string `json:"managed_storage,omitempty"`
}

const (
	StorageVerified   = "verified"
	StorageUnwritable = "unwritable"
)

type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ValidToken accepts the unpadded URL-safe alphabet used by the provider.
func ValidToken(token string) bool {
	if token == "" || len(token) > 512 {
		return false
	}
	for _, c := range token {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

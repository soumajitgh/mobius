package api

import (
	"encoding/json"
	"net/http"
)

type healthHandler struct{}

func (healthHandler) GetHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	// The scalar-only response cannot fail to marshal. The client may disconnect while writing.
	_ = json.NewEncoder(w).Encode(Health{Status: HealthStatusOk})
}

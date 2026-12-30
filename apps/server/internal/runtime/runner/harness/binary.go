package harness

import (
	"fmt"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// Binary returns the path of one of a harness's programs: from the version the
// server installed, or from the image when version is empty.
func Binary(kind, version, name string) (string, error) {
	if version != "" {
		if _, ok := adapters[kind]; !ok || !protocol.ValidHarnessVersion(version) {
			return "", fmt.Errorf("invalid %q harness version %q", kind, version)
		}
	}
	return protocol.HarnessBinary(kind, version, name), nil
}

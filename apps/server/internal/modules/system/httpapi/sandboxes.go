package httpapi

import (
	"context"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"go.uber.org/zap"
)

const sandboxImagesPath = "/api/v1/sandboxes/images"

type SandboxImage struct {
	Available bool   `json:"available" doc:"True when the image is on the server's Docker host and built from the Mobius base image."`
	Name      string `json:"name" doc:"Name a project sets as sandbox_image."`
	Reference string `json:"reference" doc:"Docker image reference the server runs for this name."`
}

type SandboxImageList struct {
	Images []SandboxImage `json:"items" doc:"Configured sandbox images, ordered by name."`
}

// SandboxRoutes mounts GET /api/v1/sandboxes/images.
func SandboxRoutes(reads httpkit.Group, images sandbox.Catalog, logger *zap.SugaredLogger) {
	h := sandboxHandlers{images: images, logger: logger}
	httpkit.Register(reads, httpkit.Operation{
		ID: "listSandboxImages", Method: http.MethodGet, Path: sandboxImagesPath, Tag: "Sandboxes",
		Summary: "List sandbox images",
		Description: "Lists the sandbox images the server administrator configured in MOBIUS_SERVER_SANDBOX_IMAGES, " +
			"which a project can choose instead of the Mobius base image. The list is empty when none are " +
			"configured.",
		Returns: "Configured sandbox images.",
	}, h.sandboxImages)
}

type sandboxHandlers struct {
	images sandbox.Catalog
	logger *zap.SugaredLogger
}

func (h sandboxHandlers) sandboxImages(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[SandboxImageList], error) {
	out := SandboxImageList{Images: []SandboxImage{}}
	if h.images != nil {
		statuses, err := h.images.ImageStatuses(ctx)
		if err != nil {
			if h.logger != nil {
				h.logger.Errorw("list sandbox images", "error", err)
			}
			return nil, httpkit.FailureInternalError.Problem()
		}
		for _, s := range statuses {
			out.Images = append(out.Images, SandboxImage{Name: s.Name, Reference: s.Reference, Available: s.Available})
		}
	}
	return httpkit.Respond(out), nil
}

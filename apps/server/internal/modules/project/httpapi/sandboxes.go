package httpapi

import (
	"context"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"go.uber.org/zap"
)

func SandboxRoutes(reads httpkit.Group, images sandbox.Catalog, logger *zap.SugaredLogger) {
	h := projectHandlers{images: images, logger: logger}
	httpkit.Register(reads, httpkit.Operation{
		ID: "listSandboxImages", Method: http.MethodGet, Path: sandboxImagesPath, Tag: "Sandboxes",
		Summary: "List sandbox images",
		Description: "Lists the sandbox images the server administrator configured in MOBIUS_SERVER_SANDBOX_IMAGES, " +
			"which a project can choose instead of the Mobius base image. The list is empty when none are " +
			"configured.",
		Returns: "Configured sandbox images.",
	}, h.sandboxImages)
}

func (h projectHandlers) sandboxImages(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[SandboxImageList], error) {
	out := SandboxImageList{Images: []SandboxImage{}}
	if h.images != nil {
		statuses, err := h.images.ImageStatuses(ctx)
		if err != nil {
			return nil, h.fail("list sandbox images", err)
		}
		for _, s := range statuses {
			out.Images = append(out.Images, SandboxImage{Name: s.Name, Reference: s.Reference, Available: s.Available})
		}
	}
	return httpkit.Respond(out), nil
}

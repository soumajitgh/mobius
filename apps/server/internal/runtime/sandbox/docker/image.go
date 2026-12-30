package docker

import (
	"context"

	"github.com/moby/moby/api/types/image"
)

func (b *Backend) InspectImage(ctx context.Context, ref string) (image.InspectResponse, error) {
	result, err := b.client.ImageInspect(ctx, ref)
	return result.InspectResponse, err
}

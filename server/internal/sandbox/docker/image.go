package docker

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
)

// BuildImage streams a Docker build context tar archive to the engine.
func (b *Backend) BuildImage(ctx context.Context, buildContext io.Reader, options client.ImageBuildOptions) error {
	result, err := b.client.ImageBuild(ctx, buildContext, options)
	if err != nil {
		return err
	}
	defer result.Body.Close()
	dec := json.NewDecoder(result.Body)
	for {
		var message struct {
			Error string `json:"error"`
		}
		err := dec.Decode(&message)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if message.Error != "" {
			return errors.New(message.Error)
		}
	}
}

func (b *Backend) InspectImage(ctx context.Context, ref string) (image.InspectResponse, error) {
	result, err := b.client.ImageInspect(ctx, ref)
	return result.InspectResponse, err
}

func (b *Backend) FindImages(ctx context.Context, labels map[string]string) ([]image.Summary, error) {
	filters := make(client.Filters)
	for key, value := range labels {
		filters.Add("label", key+"="+value)
	}
	result, err := b.client.ImageList(ctx, client.ImageListOptions{All: true, Filters: filters})
	return result.Items, err
}

func (b *Backend) CommitImage(ctx context.Context, id string, options client.ContainerCommitOptions) (string, error) {
	if _, err := b.inspect(ctx, id); err != nil {
		return "", err
	}
	result, err := b.client.ContainerCommit(ctx, id, options)
	return result.ID, err
}

func (b *Backend) TagImage(ctx context.Context, imageID, tag string) error {
	_, err := b.client.ImageTag(ctx, client.ImageTagOptions{Source: imageID, Target: tag})
	return err
}

func (b *Backend) RemoveImage(ctx context.Context, ref string) error {
	_, err := b.client.ImageRemove(ctx, ref, client.ImageRemoveOptions{})
	return ignoreMissing(err)
}

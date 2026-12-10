package docker

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
)

// BuildImage streams a Docker build context tar archive to the engine.
func (b *Backend) BuildImage(ctx context.Context, buildContext io.Reader, options client.ImageBuildOptions) error {
	return b.buildImage(ctx, buildContext, options, nil)
}

// BuildImageFromDir streams a host directory as a Docker build context and
// reports build output lines to onLog when non-nil.
func (b *Backend) BuildImageFromDir(ctx context.Context, dir string, options client.ImageBuildOptions, onLog func(string)) error {
	pr, pw := io.Pipe()
	go func() {
		err := tarDirectory(dir, pw)
		_ = pw.CloseWithError(err)
	}()
	err := b.buildImage(ctx, pr, options, onLog)
	_ = pr.Close()
	return err
}

func (b *Backend) buildImage(ctx context.Context, buildContext io.Reader, options client.ImageBuildOptions, onLog func(string)) error {
	result, err := b.client.ImageBuild(ctx, buildContext, options)
	if err != nil {
		return err
	}
	defer result.Body.Close()
	dec := json.NewDecoder(result.Body)
	for {
		var message struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
		}
		err := dec.Decode(&message)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if onLog != nil {
			if line := strings.TrimSpace(message.Stream); line != "" {
				onLog(line)
			}
		}
		if message.Error != "" {
			return errors.New(message.Error)
		}
	}
}

func tarDirectory(root string, w io.Writer) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if d.Name() == ".git" && d.IsDir() {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		var link string
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(p)
			if err != nil {
				return err
			}
		} else if !info.Mode().IsRegular() && !info.IsDir() {
			return nil
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if err != nil {
		_ = tw.Close()
		return err
	}
	return tw.Close()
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

func (b *Backend) TagImage(ctx context.Context, imageID, tag string) error {
	_, err := b.client.ImageTag(ctx, client.ImageTagOptions{Source: imageID, Target: tag})
	return err
}

func (b *Backend) RemoveImage(ctx context.Context, ref string) error {
	_, err := b.client.ImageRemove(ctx, ref, client.ImageRemoveOptions{})
	return ignoreMissing(err)
}

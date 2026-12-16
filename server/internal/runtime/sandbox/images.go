package sandbox

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/distribution/reference"
)

// BaseLabel marks the Mobius base image. Images built FROM it inherit the
// label, so a project image without it lacks the runner and is refused.
const BaseLabel = "mobius.sandbox.base"

// MaxImageName bounds a sandbox image name.
const MaxImageName = 63

var imageName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// Images are the sandbox images an installation offers its projects, by
// name. A project without an image runs BaseImageTag. The administrator
// builds or pulls each image on the Docker host: Mobius never pulls one.
type Images map[string]string

// ValidImageName reports whether name can name a sandbox image.
func ValidImageName(name string) bool { return imageName.MatchString(name) }

func (i Images) Validate() error {
	for name, ref := range i {
		if !ValidImageName(name) {
			return fmt.Errorf("sandbox image name %q must be 1 to %d lowercase letters, digits, '.', '_' or '-', starting with a letter or digit", name, MaxImageName)
		}
		if strings.TrimSpace(ref) != ref || ref == "" {
			return fmt.Errorf("sandbox image %q needs a Docker image reference", name)
		}
		if _, err := reference.ParseNormalizedNamed(ref); err != nil {
			return fmt.Errorf("sandbox image %q: invalid Docker image reference %q: %w", name, ref, err)
		}
	}
	return nil
}

// ImageStatus describes one configured sandbox image.
type ImageStatus struct {
	Name      string
	Reference string
	// Available is true when the image is on the Docker host and built from
	// the Mobius base image, so sessions can run it.
	Available bool
}

var (
	// ErrImageNotConfigured reports a project image name the server does not
	// offer.
	ErrImageNotConfigured = errors.New("sandbox image is not configured")
	// ErrImageMissing reports a configured image that is not on the Docker
	// host.
	ErrImageMissing = errors.New("sandbox image is missing")
	// ErrNotSandboxImage reports an image not built from the base image.
	ErrNotSandboxImage = errors.New("sandbox image is not built from " + BaseImageTag)
)

// ImageError reports why a project's sandbox image cannot run. It matches
// one of ErrImageNotConfigured, ErrImageMissing and ErrNotSandboxImage.
type ImageError struct {
	Name      string
	Reference string
	Err       error
}

func (e *ImageError) Error() string {
	if e.Reference == "" {
		return fmt.Sprintf("%v: %q", e.Err, e.Name)
	}
	return fmt.Sprintf("%v: %q (%s)", e.Err, e.Name, e.Reference)
}

func (e *ImageError) Unwrap() error { return e.Err }

// Catalog lists the sandbox images projects choose from. Lifecycle
// implements it.
type Catalog interface {
	HasImage(name string) bool
	ImageStatuses(ctx context.Context) ([]ImageStatus, error)
}

// HasImage reports whether the server offers a sandbox image by that name.
func (m *Lifecycle) HasImage(name string) bool {
	_, ok := m.images[name]
	return ok
}

// ImageStatuses lists the configured sandbox images by name, and whether each
// can run now.
func (m *Lifecycle) ImageStatuses(ctx context.Context) ([]ImageStatus, error) {
	names := make([]string, 0, len(m.images))
	for name := range m.images {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]ImageStatus, 0, len(names))
	for _, name := range names {
		_, err := m.imageID(ctx, name)
		var imageErr *ImageError
		if err != nil && !errors.As(err, &imageErr) {
			return nil, err
		}
		out = append(out, ImageStatus{Name: name, Reference: m.images[name], Available: err == nil})
	}
	return out, nil
}

// imageID resolves a project's sandbox image to the ID of the image a new
// container runs: the base image when name is empty.
func (m *Lifecycle) imageID(ctx context.Context, name string) (string, error) {
	if name == "" {
		base, err := m.engine.InspectImage(ctx, BaseImageTag)
		if errdefs.IsNotFound(err) {
			return "", ErrNoBaseImage
		} else if err != nil {
			return "", fmt.Errorf("inspect %s: %w", BaseImageTag, err)
		}
		return base.ID, nil
	}
	ref, ok := m.images[name]
	if !ok {
		return "", &ImageError{Name: name, Err: ErrImageNotConfigured}
	}
	img, err := m.engine.InspectImage(ctx, ref)
	if errdefs.IsNotFound(err) {
		return "", &ImageError{Name: name, Reference: ref, Err: ErrImageMissing}
	} else if err != nil {
		return "", fmt.Errorf("inspect %s: %w", ref, err)
	}
	if img.Config == nil || img.Config.Labels[BaseLabel] == "" {
		return "", &ImageError{Name: name, Reference: ref, Err: ErrNotSandboxImage}
	}
	return img.ID, nil
}

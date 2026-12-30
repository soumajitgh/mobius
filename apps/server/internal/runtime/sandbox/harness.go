package sandbox

import (
	"context"
	"strings"
)

const (
	harnessLabel           = "mobius.harness.install"
	harnessContainerPrefix = "mobius-harness-"
	// harnessesLabel lists the harness versions an image bundles, as
	// comma-separated name=version pairs.
	harnessesLabel = "mobius.sandbox.harnesses"
)

// UseHarnesses mounts the harness versions in root, which must exist, in every
// container. Call it before any container starts.
func (m *Lifecycle) UseHarnesses(root string) { m.harnesses = root }

// RunHarness runs use in a throwaway container with only dir mounted for
// writing, to install and check a harness version.
func (m *Lifecycle) RunHarness(ctx context.Context, dir string, use TaskFunc) error {
	return m.runTask(ctx, task{kind: "harness", label: harnessLabel, prefix: harnessContainerPrefix, dir: dir}, use)
}

// BaseHarnesses returns the base image's architecture, in Go's naming, and the
// harness versions it bundles. An image built before it recorded them has none.
func (m *Lifecycle) BaseHarnesses(ctx context.Context) (arch string, bundled map[string]string, err error) {
	id, err := m.imageID(ctx, "")
	if err != nil {
		return "", nil, err
	}
	image, err := m.engine.InspectImage(ctx, id)
	if err != nil {
		return "", nil, err
	}
	if image.Config != nil {
		bundled = parseHarnesses(image.Config.Labels[harnessesLabel])
	}
	return image.Architecture, bundled, nil
}

func parseHarnesses(label string) map[string]string {
	out := map[string]string{}
	for pair := range strings.SplitSeq(label, ",") {
		if name, version, ok := strings.Cut(strings.TrimSpace(pair), "="); ok && name != "" && version != "" {
			out[name] = version
		}
	}
	return out
}

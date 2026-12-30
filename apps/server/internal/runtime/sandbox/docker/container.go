package docker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

const (
	ManagedLabel = "mobius.managed"
	// LayoutLabel records the mounts and environment a container was created
	// with. A container of another layout is replaced, not repaired: Docker
	// fixes both when it creates a container.
	LayoutLabel = "mobius.sandbox.layout"
	Layout      = "3"
	// LoginLabel records the host directory of the CLI sign-in a container
	// mounts. Containers without one do not have the label.
	LoginLabel = "mobius.sandbox.login"

	workspaceTarget = "/workspace"
	// WorkspaceTarget is where ContainerSpec.Workspace is mounted.
	WorkspaceTarget    = workspaceTarget
	sessionStateTarget = "/var/lib/mobius-session"
	// toolsTarget is the project's tool cache: mise, rustup and Cargo keep
	// the toolchains they install there, so every session of the project
	// reuses them.
	toolsTarget    = "/var/lib/mobius-tools"
	loginTarget    = "/var/lib/mobius-login"
	fallbackUserID = 10001
	defaultPath    = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
)

var (
	containerID = regexp.MustCompile("^[0-9a-f]{64}$")
	imageID     = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
)

type ContainerSpec struct {
	Name         string
	ImageID      string
	Workspace    string
	SessionState string
	// Tools is the project's tool cache, mounted at /var/lib/mobius-tools.
	// It is optional.
	Tools string
	// Login is the CLI sign-in the session's harness uses, mounted at
	// /var/lib/mobius-login. It is optional.
	Login string
	// Harnesses holds the harness versions the server installed, mounted
	// read-only at protocol.HarnessRoot. It is optional.
	Harnesses string
	Labels    map[string]string
	// NanoCPUs and MemoryBytes cap the container's CPU and memory; 0 leaves
	// the resource uncapped. PIDs must be positive.
	NanoCPUs    int64
	MemoryBytes int64
	PIDs        int64
}

type Container struct {
	ID      string
	Name    string
	ImageID string
	Running bool
	Failed  bool
	Health  string
	Labels  map[string]string
	// Workspace is the host directory mounted at /workspace.
	Workspace string
	// NanoCPUs and MemoryBytes are the container's resource caps; 0 is
	// uncapped.
	NanoCPUs    int64
	MemoryBytes int64
}

func (b *Backend) Create(ctx context.Context, spec ContainerSpec) error {
	if !imageID.MatchString(spec.ImageID) {
		return errors.New("runtime requires an immutable Docker image ID")
	}
	img, err := b.InspectImage(ctx, spec.ImageID)
	if err != nil {
		return err
	}
	if img.ID != spec.ImageID || (img.Config != nil && len(img.Config.Volumes) != 0) {
		return errors.New("unexpected runtime image ID or image-declared volumes")
	}
	workspace, user, err := b.workspace(spec.Workspace)
	if err != nil {
		return err
	}
	binds, err := b.binds(spec, workspace, user)
	if err != nil {
		return err
	}
	mounts := make([]mount.Mount, 0, len(binds))
	for _, bind := range binds {
		mounts = append(mounts, mount.Mount{
			Type: mount.TypeBind, Source: bind.source, Target: bind.target, ReadOnly: bind.readOnly,
			BindOptions: &mount.BindOptions{NonRecursive: true},
		})
	}
	var imageEnv []string
	if img.Config != nil {
		imageEnv = img.Config.Env
	}
	labels := maps.Clone(spec.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	labels[LayoutLabel] = Layout
	if spec.Login != "" {
		labels[LoginLabel] = spec.Login
	}

	_, err = b.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: spec.Name,
		Config: &container.Config{
			Image: spec.ImageID, User: user, WorkingDir: workspaceTarget, Labels: labels,
			Env: environment(spec, imageEnv),
		},
		HostConfig: &container.HostConfig{
			NetworkMode:   "bridge",
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyDisabled},
			CapDrop:       []string{"ALL"},
			SecurityOpt:   []string{"no-new-privileges"},
			Resources: container.Resources{
				NanoCPUs: spec.NanoCPUs, Memory: spec.MemoryBytes, MemorySwap: spec.MemoryBytes, PidsLimit: &spec.PIDs,
			},
			Mounts: mounts,
		},
	})
	return err
}

// Find discovers containers by exact label values, including stopped containers.
func (b *Backend) Find(ctx context.Context, labels map[string]string) ([]Container, error) {
	filters := make(client.Filters)
	for key, value := range labels {
		filters.Add("label", key+"="+value)
	}
	list, err := b.client.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return nil, err
	}
	found := make([]Container, 0, len(list.Items))
	for _, candidate := range list.Items {
		cur, err := b.inspect(ctx, candidate.ID)
		if errdefs.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for key, value := range labels {
			if cur.Config.Labels[key] != value {
				return nil, errors.New("runtime labels changed during discovery")
			}
		}
		found = append(found, summarize(cur))
	}
	return found, nil
}

func (b *Backend) Verify(ctx context.Context, id string, spec ContainerSpec) error {
	workspace, user, err := b.workspace(spec.Workspace)
	if err != nil {
		return err
	}
	wantMounts, err := b.binds(spec, workspace, user)
	if err != nil {
		return err
	}
	cur, err := b.inspect(ctx, id)
	if err != nil {
		return err
	}
	for key, value := range spec.Labels {
		if cur.Config.Labels[key] != value {
			return errors.New("runtime ownership does not match")
		}
	}
	h := cur.HostConfig
	if cur.Image != spec.ImageID || strings.TrimPrefix(cur.Name, "/") != spec.Name ||
		cur.Config.User != user || cur.Config.WorkingDir != workspaceTarget ||
		h == nil || h.Privileged || h.NetworkMode != "bridge" || h.PublishAllPorts ||
		len(h.PortBindings) != 0 || len(h.Devices) != 0 || len(h.DeviceRequests) != 0 ||
		len(h.CapAdd) != 0 || !slices.Contains(h.CapDrop, "ALL") || !slices.Contains(h.SecurityOpt, "no-new-privileges") ||
		len(h.Binds) != 0 || len(h.Mounts) != len(wantMounts) || len(cur.Mounts) != len(wantMounts) ||
		h.NanoCPUs != spec.NanoCPUs || h.Memory != spec.MemoryBytes || h.MemorySwap != spec.MemoryBytes ||
		h.PidsLimit == nil || *h.PidsLimit <= 0 {
		return errors.New("runtime isolation policy does not match")
	}
	for _, want := range wantMounts {
		matchedHost := false
		for _, m := range h.Mounts {
			if m.Type == mount.TypeBind && m.Source == want.source && m.Target == want.target && m.ReadOnly == want.readOnly &&
				m.BindOptions != nil && m.BindOptions.NonRecursive {
				matchedHost = true
				break
			}
		}
		matchedActive := false
		for _, active := range cur.Mounts {
			if active.Type == mount.TypeBind && active.Source == want.source && active.Destination == want.target && active.RW != want.readOnly {
				matchedActive = true
				break
			}
		}
		if !matchedHost || !matchedActive {
			return errors.New("runtime mount does not match")
		}
	}
	return nil
}

// bind is a host directory mounted into a session container.
type bind struct {
	source, target string
	readOnly       bool
}

// binds resolves the directories a container mounts: the workspace, then the
// session state, tool cache and CLI sign-in when the spec has them. Each must
// belong to the workspace's owner, who runs the container. The harness versions
// come last: they are read-only, so their owner does not matter.
func (b *Backend) binds(spec ContainerSpec, workspace, user string) ([]bind, error) {
	out := []bind{{source: workspace, target: workspaceTarget}}
	for _, extra := range []struct{ path, target, label string }{
		{spec.SessionState, sessionStateTarget, "session state"},
		{spec.Tools, toolsTarget, "tool cache"},
		{spec.Login, loginTarget, "CLI sign-in"},
	} {
		if extra.path == "" {
			continue
		}
		dir, owner, err := b.workspace(extra.path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", extra.label, err)
		}
		if owner != user {
			return nil, fmt.Errorf("%s owner %s differs from workspace owner %s", extra.label, owner, user)
		}
		out = append(out, bind{source: dir, target: extra.target})
	}
	if spec.Harnesses != "" {
		dir, _, err := b.workspace(spec.Harnesses)
		if err != nil {
			return nil, fmt.Errorf("harness versions: %w", err)
		}
		out = append(out, bind{source: dir, target: protocol.HarnessRoot, readOnly: true})
	}
	return out, nil
}

// environment is what every process in the container starts with. HOME is
// the session's persistent home, which the harnesses also use, so nothing a
// tool keeps in its home lands in the repository clone. With a tool cache,
// mise's shims come first on the image's own PATH, so a project image that
// extends PATH keeps its tools, and a shim with no version pinned for the
// directory runs the image's own copy of the tool.
func environment(spec ContainerSpec, imageEnv []string) []string {
	home := workspaceTarget
	if spec.SessionState != "" {
		home = sessionStateTarget + "/home"
	}
	env := []string{"HOME=" + home}
	if spec.Tools == "" {
		return env
	}
	path := defaultPath
	for _, kv := range imageEnv {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok && v != "" {
			path = v
		}
	}
	return append(env,
		"PATH="+toolsTarget+"/mise/shims:"+path,
		"MISE_DATA_DIR="+toolsTarget+"/mise",
		"MISE_CACHE_DIR="+toolsTarget+"/cache",
		// The sandbox runs the repository's code anyway; trusting its
		// mise.toml lets mise read it without a prompt.
		"MISE_TRUSTED_CONFIG_PATHS="+workspaceTarget,
		"MISE_YES=1",
		"RUSTUP_HOME="+toolsTarget+"/rustup",
		"CARGO_HOME="+toolsTarget+"/cargo",
	)
}

func (b *Backend) Start(ctx context.Context, id string) error {
	if _, err := b.inspect(ctx, id); err != nil {
		return err
	}
	_, err := b.client.ContainerStart(ctx, id, client.ContainerStartOptions{})
	return err
}

func (b *Backend) Stop(ctx context.Context, id string) error {
	if _, err := b.inspect(ctx, id); err != nil {
		return ignoreMissing(err)
	}
	_, err := b.client.ContainerStop(ctx, id, client.ContainerStopOptions{})
	return ignoreMissing(err)
}

func (b *Backend) Discard(ctx context.Context, id string) error {
	if _, err := b.inspect(ctx, id); err != nil {
		return ignoreMissing(err)
	}
	_, err := b.client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	return ignoreMissing(err)
}

func ignoreMissing(err error) error {
	if errdefs.IsNotFound(err) {
		return nil
	}
	return err
}

func (b *Backend) inspect(ctx context.Context, id string) (container.InspectResponse, error) {
	if !containerID.MatchString(id) {
		return container.InspectResponse{}, fmt.Errorf("invalid Docker container ID %q", id)
	}
	result, err := b.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return container.InspectResponse{}, err
	}
	cur := result.Container
	if cur.ID != id || cur.Config == nil || cur.Config.Labels[ManagedLabel] != "true" {
		return container.InspectResponse{}, fmt.Errorf("container %q is not managed by Mobius", id)
	}
	return cur, nil
}

func summarize(cur container.InspectResponse) Container {
	c := Container{ID: cur.ID, Name: strings.TrimPrefix(cur.Name, "/"), ImageID: cur.Image}
	if cur.Config != nil {
		c.Labels = cur.Config.Labels
	}
	if h := cur.HostConfig; h != nil {
		c.NanoCPUs, c.MemoryBytes = h.NanoCPUs, h.Memory
	}
	for _, m := range cur.Mounts {
		if m.Destination == workspaceTarget {
			c.Workspace = m.Source
		}
	}
	if state := cur.State; state != nil {
		c.Running = state.Status == container.StateRunning
		c.Failed = state.OOMKilled || state.Error != "" || state.Status == container.StateDead
		if state.Health != nil {
			c.Health = string(state.Health.Status)
		}
	}
	return c
}

func (b *Backend) workspace(path string) (string, string, error) {
	if !filepath.IsAbs(path) {
		return "", "", errors.New("workspace path must be absolute")
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", fmt.Errorf("resolve workspace: %w", err)
	}
	for _, host := range []string{b.client.DaemonHost(), client.DefaultDockerHost} {
		if socket, ok := strings.CutPrefix(host, "unix://"); ok {
			if target, err := filepath.EvalSymlinks(socket); err == nil {
				rel, err := filepath.Rel(realPath, target)
				if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					return "", "", errors.New("workspace must not contain the Docker socket")
				}
			}
		}
	}
	info, err := os.Stat(realPath)
	if err != nil {
		return "", "", err
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("workspace %q must be a directory", realPath)
	}
	owner := info.Sys().(*syscall.Stat_t)
	uid, gid := owner.Uid, owner.Gid
	if uid == 0 {
		uid = fallbackUserID
	}
	if gid == 0 {
		gid = fallbackUserID
	}
	permissions := info.Mode().Perm()
	switch {
	case uid == owner.Uid:
		permissions >>= 6
	case gid == owner.Gid:
		permissions >>= 3
	}
	user := fmt.Sprintf("%d:%d", uid, gid)
	if permissions&0o7 != 0o7 {
		return "", "", fmt.Errorf("workspace %q must grant read, write, and search permissions to %s", realPath, user)
	}
	return realPath, user, nil
}

package docker

import (
	"context"
	"errors"
	"fmt"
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
)

const (
	ManagedLabel       = "mobius.managed"
	workspaceTarget    = "/workspace"
	sessionStateTarget = "/var/lib/mobius-session"
	fallbackUserID     = 10001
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
	Labels       map[string]string
	NanoCPUs     int64
	MemoryBytes  int64
	PIDs         int64
}

type Container struct {
	ID      string
	Name    string
	ImageID string
	Running bool
	Failed  bool
	Health  string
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
	mounts := []mount.Mount{{
		Type: mount.TypeBind, Source: workspace, Target: workspaceTarget,
		BindOptions: &mount.BindOptions{NonRecursive: true},
	}}
	if spec.SessionState != "" {
		stateDir, stateUser, err := b.workspace(spec.SessionState)
		if err != nil {
			return fmt.Errorf("session state: %w", err)
		}
		if stateUser != user {
			return fmt.Errorf("session state owner %s differs from workspace owner %s", stateUser, user)
		}
		mounts = append(mounts, mount.Mount{
			Type: mount.TypeBind, Source: stateDir, Target: sessionStateTarget,
			BindOptions: &mount.BindOptions{NonRecursive: true},
		})
	}

	_, err = b.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: spec.Name,
		Config: &container.Config{
			Image: spec.ImageID, User: user, WorkingDir: workspaceTarget, Labels: spec.Labels,
			Env: []string{"HOME=/workspace"},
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

func (b *Backend) Inspect(ctx context.Context, id string) (Container, error) {
	cur, err := b.inspect(ctx, id)
	if err != nil {
		return Container{}, err
	}
	return summarize(cur), nil
}

func (b *Backend) Verify(ctx context.Context, id string, spec ContainerSpec) error {
	workspace, user, err := b.workspace(spec.Workspace)
	if err != nil {
		return err
	}
	wantMounts := []struct{ source, target string }{{workspace, workspaceTarget}}
	if spec.SessionState != "" {
		stateDir, stateUser, err := b.workspace(spec.SessionState)
		if err != nil {
			return fmt.Errorf("session state: %w", err)
		}
		if stateUser != user {
			return fmt.Errorf("session state owner %s differs from workspace owner %s", stateUser, user)
		}
		wantMounts = append(wantMounts, struct{ source, target string }{stateDir, sessionStateTarget})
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
		h.NanoCPUs <= 0 || h.Memory <= 0 || h.MemorySwap != h.Memory || h.PidsLimit == nil || *h.PidsLimit <= 0 {
		return errors.New("runtime isolation policy does not match")
	}
	for _, want := range wantMounts {
		matchedHost := false
		for _, m := range h.Mounts {
			if m.Type == mount.TypeBind && m.Source == want.source && m.Target == want.target && !m.ReadOnly &&
				m.BindOptions != nil && m.BindOptions.NonRecursive {
				matchedHost = true
				break
			}
		}
		matchedActive := false
		for _, active := range cur.Mounts {
			if active.Type == mount.TypeBind && active.Source == want.source && active.Destination == want.target && active.RW {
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

func (b *Backend) Restart(ctx context.Context, id string) error {
	if _, err := b.inspect(ctx, id); err != nil {
		return err
	}
	_, err := b.client.ContainerRestart(ctx, id, client.ContainerRestartOptions{})
	return err
}

func (b *Backend) Remove(ctx context.Context, id string) error {
	if _, err := b.inspect(ctx, id); err != nil {
		return ignoreMissing(err)
	}
	_, err := b.client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{})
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

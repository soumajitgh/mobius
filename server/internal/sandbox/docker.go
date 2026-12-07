package sandbox

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

const (
	managedLabel       = "mobius.managed"
	containerWorkspace = "/workspace"
	defaultCPUs        = 2
	defaultMemoryBytes = 2 << 30
	defaultPIDs        = 512
	fallbackUserID     = 1000
)

var containerID = regexp.MustCompile("^[0-9a-f]{64}$")

type DockerSandbox struct {
	client        *client.Client
	workspaceRoot string
}

var _ Sandbox = (*DockerSandbox)(nil)

// NewDocker connects to Docker using the standard DOCKER_* environment variables.
// The trusted workspace root must exist and be available at the same path to
// the Docker daemon. The caller must close the returned sandbox.
func NewDocker(ctx context.Context, workspaceRoot string) (*DockerSandbox, error) {
	if workspaceRoot == "" {
		return nil, fmt.Errorf("workspace root is required")
	}
	absoluteRoot, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}
	root, err := filepath.EvalSymlinks(absoluteRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("stat workspace root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("workspace root %q must be a directory", root)
	}

	return connectDocker(ctx, root)
}

// NewEnvironmentDocker initializes Docker for mount-free builds and Docker-managed project volumes.
func NewEnvironmentDocker(ctx context.Context) (*DockerSandbox, error) { return connectDocker(ctx, "") }

func connectDocker(ctx context.Context, root string) (*DockerSandbox, error) {
	docker, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("configure Docker client: %w", err)
	}
	if _, err := docker.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true}); err != nil {
		_ = docker.Close()
		return nil, fmt.Errorf("connect to Docker: %w", err)
	}
	return &DockerSandbox{client: docker, workspaceRoot: root}, nil
}

func (s *DockerSandbox) Close() error {
	return s.client.Close()
}

// Create uses an image already available to the daemon. If Docker creates the
// container but inspection fails, the returned Info still carries its ID.
func (s *DockerSandbox) Create(ctx context.Context, config Config) (Info, error) {
	if strings.TrimSpace(config.Image) == "" {
		return Info{}, fmt.Errorf("sandbox image is required")
	}
	workspace, user, err := s.workspace(config.WorkspacePath)
	if err != nil {
		return Info{}, err
	}
	cpus := config.CPUs
	if cpus == 0 {
		cpus = defaultCPUs
	}
	nanoCPUs := math.Round(cpus * 1e9)
	if math.IsNaN(nanoCPUs) || nanoCPUs < 1 || nanoCPUs >= float64(math.MaxInt64) {
		return Info{}, fmt.Errorf("invalid sandbox CPU limit %v", cpus)
	}
	memory := config.MemoryBytes
	if memory < 0 {
		return Info{}, fmt.Errorf("invalid sandbox memory limit %d", memory)
	}
	if memory == 0 {
		memory = defaultMemoryBytes
	}
	env := make([]string, 0, len(config.Env))
	for key, value := range config.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return Info{}, fmt.Errorf("invalid sandbox environment variable %q", key)
		}
		env = append(env, key+"="+value)
	}
	sort.Strings(env)

	pids := int64(defaultPIDs)
	created, err := s.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: config.Name,
		Config: &container.Config{
			Image:      config.Image,
			User:       user,
			WorkingDir: containerWorkspace,
			Env:        env,
			Labels:     map[string]string{managedLabel: "true"},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:   "bridge",
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyDisabled},
			CapDrop:       []string{"ALL"},
			SecurityOpt:   []string{"no-new-privileges"},
			Resources: container.Resources{
				NanoCPUs:   int64(nanoCPUs),
				Memory:     memory,
				MemorySwap: memory,
				PidsLimit:  &pids,
			},
			Mounts: []mount.Mount{{
				Type:        mount.TypeBind,
				Source:      workspace,
				Target:      containerWorkspace,
				BindOptions: &mount.BindOptions{NonRecursive: true},
			}},
		},
	})
	if err != nil {
		return Info{}, fmt.Errorf("create Docker sandbox: %w", err)
	}
	info, err := s.Inspect(ctx, created.ID)
	if err != nil {
		return Info{ID: created.ID}, err
	}
	return info, nil
}

func (s *DockerSandbox) Start(ctx context.Context, id string) error {
	if _, err := s.inspectManaged(ctx, id); err != nil {
		return err
	}
	if _, err := s.client.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start sandbox %q: %w", id, err)
	}
	return nil
}

func (s *DockerSandbox) Stop(ctx context.Context, id string) error {
	if _, err := s.inspectManaged(ctx, id); err != nil {
		if errdefs.IsNotFound(err) {
			return nil
		}
		return err
	}
	if _, err := s.client.ContainerStop(ctx, id, client.ContainerStopOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("stop sandbox %q: %w", id, err)
	}
	return nil
}

func (s *DockerSandbox) Inspect(ctx context.Context, id string) (Info, error) {
	current, err := s.inspectManaged(ctx, id)
	if err != nil {
		return Info{}, err
	}
	created, err := time.Parse(time.RFC3339Nano, current.Created)
	if err != nil {
		return Info{}, fmt.Errorf("parse sandbox %q creation time: %w", id, err)
	}
	return Info{
		ID:        current.ID,
		Name:      strings.TrimPrefix(current.Name, "/"),
		Image:     current.Config.Image,
		Status:    dockerStatus(current.State),
		CreatedAt: created,
	}, nil
}

func (s *DockerSandbox) Remove(ctx context.Context, id string) error {
	if _, err := s.inspectManaged(ctx, id); err != nil {
		if errdefs.IsNotFound(err) {
			return nil
		}
		return err
	}
	if _, err := s.client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{RemoveVolumes: true}); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("remove sandbox %q: %w", id, err)
	}
	return nil
}

func (s *DockerSandbox) inspectManaged(ctx context.Context, id string) (container.InspectResponse, error) {
	if !containerID.MatchString(id) {
		return container.InspectResponse{}, fmt.Errorf("invalid Docker container ID %q", id)
	}
	result, err := s.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return container.InspectResponse{}, fmt.Errorf("inspect sandbox %q: %w", id, err)
	}
	current := result.Container
	// Docker also accepts names. Require an exact ID so a renamed or replaced
	// container cannot redirect a lifecycle request.
	if current.ID != id {
		return container.InspectResponse{}, errdefs.ErrNotFound.WithMessage(fmt.Sprintf("sandbox %q does not exist", id))
	}
	if current.Config == nil || current.Config.Labels[managedLabel] != "true" {
		return container.InspectResponse{}, fmt.Errorf("container %q is not managed by Mobius", id)
	}
	return current, nil
}

func dockerStatus(state *container.State) Status {
	if state == nil {
		return StatusUnknown
	}
	if state.OOMKilled || state.Error != "" || state.Status == container.StateDead {
		return StatusFailed
	}
	switch state.Status {
	case container.StateCreated:
		return StatusCreated
	case container.StateRunning:
		return StatusRunning
	case container.StateExited:
		// Docker also reports a nonzero exit code after some intentional stops.
		return StatusStopped
	default:
		return StatusUnknown
	}
}

func (s *DockerSandbox) workspace(path string) (string, string, error) {
	if s.workspaceRoot == "" {
		return "", "", fmt.Errorf("host workspace mounts are disabled")
	}
	if path == "" {
		return "", "", fmt.Errorf("workspace path is required")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.workspaceRoot, path)
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", fmt.Errorf("resolve workspace: %w", err)
	}
	if !isWithin(s.workspaceRoot, realPath) {
		return "", "", fmt.Errorf("workspace must be a directory beneath %q", s.workspaceRoot)
	}
	for _, host := range []string{s.client.DaemonHost(), client.DefaultDockerHost} {
		socket, unix := strings.CutPrefix(host, "unix://")
		if unix {
			if actualSocket, err := filepath.EvalSymlinks(socket); err == nil && isWithin(realPath, actualSocket) {
				return "", "", fmt.Errorf("workspace must not contain the Docker socket")
			}
		}
	}
	info, err := os.Stat(realPath)
	if err != nil {
		return "", "", fmt.Errorf("stat workspace: %w", err)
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

func isWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Docker lifecycle for Environment Agent builds. Only server code sees these
// methods. Agent tools receive a closure bound to one build container.
package sandbox

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/runner"
)

const tempLabel = "mobius.environment.temporary"
const candidateLabel = "mobius.environment.candidate"
const runnerPath = "/mobius-runner"

func envContainer(image string) (*container.Config, *container.HostConfig) {
	pids := int64(defaultPIDs)
	cfg := &container.Config{Image: image, WorkingDir: "/workspace", User: "mobius", Entrypoint: []string{runnerPath}, Cmd: []string{"environment"}, Labels: map[string]string{managedLabel: "true", tempLabel: ""}}
	host := &container.HostConfig{NetworkMode: "bridge", CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges"}, Resources: container.Resources{NanoCPUs: 2e9, Memory: defaultMemoryBytes, MemorySwap: defaultMemoryBytes, PidsLimit: &pids}}
	return cfg, host
}

// Temporary creates a stopped container so its runner can be inspected before boot.
func (s *DockerSandbox) Temporary(ctx context.Context, job, image string, build bool) (string, error) {
	cfg, host := envContainer(image)
	cfg.Labels[tempLabel] = job
	if build {
		cfg.User = "0:0"
		host.CapAdd = []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "SETUID", "SETGID", "SETFCAP"}
		host.Tmpfs = map[string]string{"/workspace": "rw,nosuid,nodev,size=128m,mode=1777"}
	} else {
		host.NetworkMode = "none"
	}
	created, err := s.client.ContainerCreate(ctx, client.ContainerCreateOptions{Config: cfg, HostConfig: host})
	return created.ID, err
}

func (s *DockerSandbox) VerifyTemporary(ctx context.Context, id, job, image, checksum string, build bool) error {
	cur, err := s.inspectManaged(ctx, id)
	if err != nil {
		return err
	}
	h := cur.HostConfig
	if cur.Config.Labels[tempLabel] != job || cur.Image != image || h == nil || h.Privileged || len(h.Binds) > 0 || len(h.Devices) > 0 || len(h.PortBindings) > 0 || !slices.Contains(h.CapDrop, "ALL") || !slices.Contains(h.SecurityOpt, "no-new-privileges") || h.Resources.Memory <= 0 || h.Resources.NanoCPUs <= 0 || h.Resources.PidsLimit == nil || *h.Resources.PidsLimit <= 0 {
		return errors.New("container isolation policy mismatch")
	}
	for _, m := range cur.Mounts {
		if !build || m.Type != mount.TypeTmpfs || m.Destination != "/workspace" {
			return errors.New("unexpected container mount")
		}
	}
	if !build && (cur.Config.User != "mobius" || len(h.CapAdd) != 0 || h.NetworkMode != "none") {
		return errors.New("validation runtime policy mismatch")
	}
	file, err := s.client.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{SourcePath: runnerPath})
	if err != nil {
		return err
	}
	defer file.Content.Close()
	ar := tar.NewReader(file.Content)
	header, err := ar.Next()
	if err != nil {
		return err
	}
	if header.Typeflag != tar.TypeReg || header.Size > 64<<20 {
		return errors.New("invalid runner file")
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, ar); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != checksum {
		return errors.New("runner checksum mismatch")
	}
	return nil
}

func (s *DockerSandbox) Operation(ctx context.Context, id string, op runner.Operation) (runner.Result, error) {
	var result runner.Result
	raw, err := json.Marshal(op)
	if err != nil {
		return result, err
	}
	proc, err := s.client.ExecCreate(ctx, id, client.ExecCreateOptions{TTY: true, AttachStdout: true, AttachStderr: true, Cmd: []string{runnerPath, "operation", string(raw)}})
	if err != nil {
		return result, err
	}
	attach, err := s.client.ExecAttach(ctx, proc.ID, client.ExecAttachOptions{TTY: true})
	if err != nil {
		return result, err
	}
	defer attach.Close()
	stop := context.AfterFunc(ctx, func() { _ = attach.Conn.SetReadDeadline(time.Now()) })
	defer stop()
	data, err := io.ReadAll(io.LimitReader(attach.Reader, 128<<10))
	if err != nil {
		return result, err
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	st, err := s.client.ExecInspect(ctx, proc.ID, client.ExecInspectOptions{})
	if err != nil {
		return result, err
	}
	if st.ExitCode != 0 || json.Unmarshal(data, &result) != nil {
		return result, errors.New("runner operation failed")
	}
	return result, nil
}

func (s *DockerSandbox) Snapshot(ctx context.Context, id, job string) (string, error) {
	cur, err := s.inspectManaged(ctx, id)
	if err != nil {
		return "", err
	}
	if cur.Config.Labels[tempLabel] != job {
		return "", errors.New("build container mismatch")
	}
	// Stop all processes, including detached package installers, before snapshot.
	if err = s.Stop(ctx, id); err != nil {
		return "", err
	}
	cfg, _ := envContainer("")
	cfg.Labels[candidateLabel] = job
	committed, err := s.client.ContainerCommit(ctx, id, client.ContainerCommitOptions{Config: cfg})
	return committed.ID, err
}

func (s *DockerSandbox) Publish(ctx context.Context, image, tag string) error {
	prior, err := s.client.ImageInspect(ctx, tag)
	if err == nil {
		if prior.ID == image {
			return nil
		}
		return errors.New("environment version tag already exists")
	}
	if !errdefs.IsNotFound(err) {
		return err
	}
	_, err = s.client.ImageTag(ctx, client.ImageTagOptions{Source: image, Target: tag})
	return err
}

func (s *DockerSandbox) Discard(ctx context.Context, id string) error {
	if _, err := s.inspectManaged(ctx, id); err != nil {
		if errdefs.IsNotFound(err) {
			return nil
		}
		return err
	}
	_, err := s.client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	if errdefs.IsNotFound(err) {
		return nil
	}
	return err
}

// Cleanup is scoped to a single durable build ID. Project containers override
// the temporary label, and the validated image is retained by exact ID.
func (s *DockerSandbox) Cleanup(ctx context.Context, job, keep string) error {
	containers, err := s.client.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", tempLabel+"="+job)})
	if err != nil {
		return err
	}
	for _, c := range containers.Items {
		if err = s.Discard(ctx, c.ID); err != nil {
			return err
		}
	}
	images, err := s.client.ImageList(ctx, client.ImageListOptions{All: true, Filters: make(client.Filters).Add("label", candidateLabel+"="+job)})
	if err != nil {
		return err
	}
	for _, img := range images.Items {
		if img.ID == keep {
			continue
		}
		if _, err = s.client.ImageRemove(ctx, img.ID, client.ImageRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// LaunchProject allocates a private Docker volume. A retry reuses the same
// owner/project container and preserves its original image pin.
func (s *DockerSandbox) LaunchProject(ctx context.Context, owner, project, image string) (string, error) {
	cfg, host := envContainer(image)
	cfg.Labels["mobius.environment.project"] = project
	cfg.Labels["mobius.environment.owner"] = owner
	name := "mobius-project-" + owner + "-" + project
	host.Mounts = []mount.Mount{{Type: mount.TypeVolume, Source: name, Target: "/workspace"}}
	created, err := s.client.ContainerCreate(ctx, client.ContainerCreateOptions{Name: name, Config: cfg, HostConfig: host})
	if errdefs.IsConflict(err) {
		existing, e := s.client.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
		if e != nil {
			return "", e
		}
		c := existing.Container
		if c.Config == nil || c.Config.Labels["mobius.environment.owner"] != owner || c.Config.Labels["mobius.environment.project"] != project || c.Image != image {
			return "", errors.New("project already pinned to another environment")
		}
		created.ID = c.ID
	} else if err != nil {
		return "", err
	}
	if err = s.Start(ctx, created.ID); err != nil {
		return "", fmt.Errorf("start project: %w", err)
	}
	return created.ID, nil
}

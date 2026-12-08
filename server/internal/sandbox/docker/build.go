package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

// Build containers keep session state in a disposable anonymous volume across stops.
func (b *Backend) CreateBuilder(ctx context.Context, s ContainerSpec, source, input string) (string, error) {
	result, err := b.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:   s.Name,
		Config: &container.Config{Image: s.ImageID, User: "0", Cmd: []string{"builder-serve"}, WorkingDir: "/workspace", Labels: s.Labels},
		HostConfig: &container.HostConfig{
			NetworkMode: "bridge", SecurityOpt: []string{"no-new-privileges"},
			Resources: container.Resources{NanoCPUs: s.NanoCPUs, Memory: s.MemoryBytes, MemorySwap: s.MemoryBytes, PidsLimit: &s.PIDs},
			Mounts: []mount.Mount{
				{Type: mount.TypeBind, Source: source, Target: "/source", ReadOnly: true, BindOptions: &mount.BindOptions{NonRecursive: true}},
				{Type: mount.TypeBind, Source: input, Target: "/run/mobius-input", ReadOnly: true},
				{Type: mount.TypeVolume, Target: "/var/lib/mobius-builder"},
			},
			Tmpfs: map[string]string{"/tmp": "mode=1777", "/workspace": "mode=0755"},
		},
	})
	return result.ID, err
}
func (b *Backend) Discard(ctx context.Context, id string) error {
	if _, err := b.inspect(ctx, id); err != nil {
		return ignoreMissing(err)
	}
	_, err := b.client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	return ignoreMissing(err)
}
func (b *Backend) Snapshot(ctx context.Context, id, tag string) (string, error) {
	return b.CommitImage(ctx, id, client.ContainerCommitOptions{Reference: tag, Changes: []string{"ENTRYPOINT [\"/mobius-runner\"]", "CMD []", "USER mobius", "WORKDIR /workspace"}})
}

// Audit the exported root filesystem from outside the container, including files
// that a modified in-container scanner could hide. Mount contents are excluded.
func (b *Backend) Audit(ctx context.Context, id string, secrets []string) (string, error) {
	if _, err := b.inspect(ctx, id); err != nil {
		return "", err
	}
	r, err := b.client.ContainerExport(ctx, id, client.ContainerExportOptions{})
	if err != nil {
		return "", err
	}
	defer r.Close()
	tr := tar.NewReader(r)
	digest := ""
	overlap := 0
	for _, s := range secrets {
		overlap = max(overlap, len(s)-1)
	}
	buf := make([]byte, 32768+overlap)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		for _, secret := range secrets {
			if secret != "" && (strings.Contains(h.Name, secret) || strings.Contains(h.Linkname, secret)) {
				return "", fmt.Errorf("credential material in filesystem metadata")
			}
		}
		switch path.Base(name) {
		case ".git-credentials", "auth.json", "id_rsa", "id_ed25519", "opencode.db":
			return "", fmt.Errorf("prohibited credential or session file in image")
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		var output io.Writer = io.Discard
		hash := sha256.New()
		if name == "mobius-runner" {
			output = hash
		}
		if err := scanFile(tr, output, secrets, buf, overlap); err != nil {
			return "", err
		}
		if name == "mobius-runner" {
			digest = fmt.Sprintf("%x", hash.Sum(nil))
		}
	}
	if digest == "" {
		return "", fmt.Errorf("runner missing in image")
	}
	return digest, nil
}
func scanFile(r io.Reader, w io.Writer, secrets []string, buf []byte, overlap int) error {
	carry := 0
	for {
		n, err := r.Read(buf[carry:])
		chunk := buf[:carry+n]
		for _, s := range secrets {
			if s != "" && bytes.Contains(chunk, []byte(s)) {
				return fmt.Errorf("credential material detected in image")
			}
		}
		if _, e := w.Write(chunk[carry:]); e != nil {
			return e
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		carry = min(len(chunk), overlap)
		copy(buf, chunk[len(chunk)-carry:])
	}
}

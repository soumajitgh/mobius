package config

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

var deploymentID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
var runnerProfileKey = regexp.MustCompile(`^MOBIUS_AGENT_[A-Z0-9_]+$`)

// DockerSandbox configures a local execution-plane provider.
type DockerSandbox struct {
	DeploymentID   string
	Host           string
	Image          string
	ApprovedImages []string
	// RunnerEnvironment is supplied by trusted deployment wiring, keyed by
	// approved image. Generic SandboxSpec requests carry no environment data.
	RunnerEnvironment map[string][]string
	Platform          string
	Limits            sandbox.ResourceLimits
	Nofile            int64
	Timeout           time.Duration
	StopGrace         time.Duration
	// ManagedStorageRoot is the data directory as seen by the Docker daemon.
	ManagedStorageRoot string
}

// LoadDockerSandbox reads sandbox settings independently of HTTP server settings.
func LoadDockerSandbox(lookup func(string) (string, bool)) (DockerSandbox, error) {
	value := withDefaults(lookup)
	cfg := DockerSandbox{
		DeploymentID: value("MOBIUS_SANDBOX_DEPLOYMENT_ID", ""),
		Host:         value("MOBIUS_DOCKER_HOST", "unix:///var/run/docker.sock"),
		Image:        value("MOBIUS_SANDBOX_IMAGE", "mobius-sandbox:dev"),
		Platform:     value("MOBIUS_SANDBOX_PLATFORM", "linux/amd64"),
	}
	if images := value("MOBIUS_SANDBOX_APPROVED_IMAGES", ""); images != "" {
		cfg.ApprovedImages = strings.Split(images, ",")
	}
	for _, setting := range []struct {
		key      string
		fallback string
		target   *int64
	}{
		{"MOBIUS_SANDBOX_CPU_MILLICORES", "0", &cfg.Limits.CPUMillicores},
		{"MOBIUS_SANDBOX_MEMORY_BYTES", "0", &cfg.Limits.MemoryBytes},
		{"MOBIUS_SANDBOX_PIDS_LIMIT", "0", &cfg.Limits.PIDsLimit},
		{"MOBIUS_SANDBOX_NOFILE_LIMIT", "65536", &cfg.Nofile},
	} {
		raw := value(setting.key, setting.fallback)
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || !decimal.MatchString(raw) {
			return DockerSandbox{}, fmt.Errorf("%s must be a nonnegative integer", setting.key)
		}
		*setting.target = parsed
	}
	var err error
	cfg.Timeout, err = time.ParseDuration(value("MOBIUS_SANDBOX_OPERATION_TIMEOUT", "120s"))
	if err != nil {
		return DockerSandbox{}, fmt.Errorf("MOBIUS_SANDBOX_OPERATION_TIMEOUT must be a duration")
	}
	cfg.StopGrace, err = time.ParseDuration(value("MOBIUS_SANDBOX_STOP_TIMEOUT", "30s"))
	if err != nil {
		return DockerSandbox{}, fmt.Errorf("MOBIUS_SANDBOX_STOP_TIMEOUT must be a duration")
	}
	return cfg, cfg.Validate()
}

func (c DockerSandbox) Validate() error {
	if !deploymentID.MatchString(c.DeploymentID) {
		return fmt.Errorf("MOBIUS_SANDBOX_DEPLOYMENT_ID must be a nonempty deployment identifier")
	}
	socket, err := url.Parse(c.Host)
	if err != nil || !strings.HasPrefix(c.Host, "unix:///") || socket.Host != "" ||
		!path.IsAbs(socket.Path) || socket.Path == "/" || socket.RawQuery != "" ||
		socket.ForceQuery || socket.Fragment != "" || socket.RawPath != "" {
		return fmt.Errorf("MOBIUS_DOCKER_HOST must be a local Unix socket URL")
	}
	if c.Image == "" || strings.TrimSpace(c.Image) != c.Image {
		return fmt.Errorf("MOBIUS_SANDBOX_IMAGE must be an image reference")
	}
	if c.ManagedStorageRoot != "" && (!path.IsAbs(c.ManagedStorageRoot) ||
		path.Clean(c.ManagedStorageRoot) != c.ManagedStorageRoot || c.ManagedStorageRoot == "/" ||
		strings.ContainsRune(c.ManagedStorageRoot, 0)) {
		return fmt.Errorf("Docker managed storage root must be a clean absolute directory path")
	}
	for _, image := range c.ApprovedImages {
		if image == "" || strings.ContainsAny(image, " \t\n\r") {
			return fmt.Errorf("MOBIUS_SANDBOX_APPROVED_IMAGES must contain comma-separated image references")
		}
	}
	approved := c.Policy().ApprovedImages
	for image, environment := range c.RunnerEnvironment {
		if !slices.Contains(approved, image) {
			return fmt.Errorf("Runner environment requires an approved image")
		}
		seen := make(map[string]bool, len(environment))
		for _, item := range environment {
			key, _, ok := strings.Cut(item, "=")
			if !ok || !runnerProfileKey.MatchString(key) || seen[key] || strings.ContainsRune(item, 0) {
				return fmt.Errorf("invalid Runner profile environment")
			}
			seen[key] = true
		}
	}
	if c.Platform != "linux/amd64" && c.Platform != "linux/arm64" {
		return fmt.Errorf("MOBIUS_SANDBOX_PLATFORM must be linux/amd64 or linux/arm64")
	}
	if c.Limits.CPUMillicores < 0 || c.Limits.MemoryBytes < 0 || c.Limits.PIDsLimit < 0 || c.Nofile <= 0 {
		return fmt.Errorf("sandbox resource limits must be nonnegative and the open file limit must be positive")
	}
	if c.StopGrace < time.Second || c.StopGrace%time.Second != 0 || c.Timeout <= c.StopGrace {
		return fmt.Errorf("sandbox stop grace must be a positive whole number of seconds less than the operation timeout")
	}
	return nil
}

func (c DockerSandbox) Policy() sandbox.Policy {
	return sandbox.Policy{ApprovedImages: append([]string{c.Image}, c.ApprovedImages...), Limits: c.Limits}
}

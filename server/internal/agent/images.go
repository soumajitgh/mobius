// Package agent resolves approved coding-agent images before provisioning.
package agent

import (
	"errors"
	"strings"

	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

const DefaultOpenCodeImage = "mobius-sandbox-opencode:dev"

// Images holds deployment-approved image references keyed by known agent.
type Images struct {
	OpenCode string
}

func LoadImages(lookup func(string) (string, bool)) Images {
	image, _ := lookup("MOBIUS_OPENCODE_SANDBOX_IMAGE")
	return Images{OpenCode: image}
}

// ConfigureDocker registers the static OpenCode image and its deployment
// profile. Keep this wiring outside the agent-agnostic Sandbox provider.
func (i Images) ConfigureDocker(cfg config.DockerSandbox, lookup func(string) (string, bool)) (config.DockerSandbox, error) {
	resolved, err := i.Resolve("opencode", sandbox.SandboxSpec{})
	if err != nil {
		return config.DockerSandbox{}, err
	}
	cfg.ApprovedImages = append(append([]string{}, cfg.ApprovedImages...), resolved.Image)
	configured := make(map[string][]string, len(cfg.RunnerEnvironment)+1)
	for image, env := range cfg.RunnerEnvironment {
		configured[image] = append([]string{}, env...)
	}
	for _, name := range []string{"MOBIUS_AGENT_MODEL_BASE_URL", "MOBIUS_AGENT_MODEL_ID", "MOBIUS_AGENT_MODEL_API_KEY"} {
		if value, ok := lookup(name); ok {
			configured[resolved.Image] = append(configured[resolved.Image], name+"="+value)
		}
	}
	cfg.RunnerEnvironment = configured
	return cfg, cfg.Validate()
}

func (i Images) Resolve(provider string, spec sandbox.SandboxSpec) (sandbox.SandboxSpec, error) {
	if provider != "opencode" {
		return sandbox.SandboxSpec{}, errors.New("unsupported coding agent")
	}
	image := i.OpenCode
	if image == "" {
		image = DefaultOpenCodeImage
	}
	if strings.TrimSpace(image) != image {
		return sandbox.SandboxSpec{}, errors.New("invalid approved coding-agent image")
	}
	spec.Image = image
	return spec, nil
}

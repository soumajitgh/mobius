package sandbox

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Policy is trusted application configuration. Images are matched exactly.
// Each configured limit is both the default and the maximum for that resource.
// Zero configuration values select 2 vCPU, 4 GiB, and 256 processes respectively.
type Policy struct {
	ApprovedImages []string
	Limits         ResourceLimits
}

func (p Policy) configured() (Policy, error) {
	p.Limits = p.Limits.withDefaults(ResourceLimits{
		CPUMillicores: 2000,
		MemoryBytes:   4 << 30,
		PIDsLimit:     256,
	})
	if p.Limits.hasNegative() {
		return Policy{}, fmt.Errorf("sandbox policy resource limits cannot be negative")
	}
	for _, image := range p.ApprovedImages {
		if !validImage(image) {
			return Policy{}, fmt.Errorf("sandbox policy contains an invalid image reference")
		}
	}
	p.ApprovedImages = slices.Clone(p.ApprovedImages)
	return p, nil
}

func (p Policy) apply(spec SandboxSpec) (SandboxSpec, error) {
	if !identifier.MatchString(spec.WorkspaceID) || !identifier.MatchString(spec.SessionID) {
		return SandboxSpec{}, fmt.Errorf("%w: invalid workspace or session ID", ErrInvalidSpec)
	}
	if spec.Generation <= 0 {
		return SandboxSpec{}, fmt.Errorf("%w: generation must be positive", ErrInvalidSpec)
	}
	if !validImage(spec.Image) {
		return SandboxSpec{}, fmt.Errorf("%w: invalid image reference", ErrInvalidSpec)
	}
	if !slices.Contains(p.ApprovedImages, spec.Image) {
		return SandboxSpec{}, fmt.Errorf("%w: image is not approved", ErrPolicyViolation)
	}
	if !identifier.MatchString(spec.Storage.WorkspaceRef) || !identifier.MatchString(spec.Storage.SessionStateRef) {
		return SandboxSpec{}, fmt.Errorf("%w: invalid workspace or session storage reference", ErrInvalidSpec)
	}

	spec.Resources = spec.Resources.withDefaults(p.Limits)
	if spec.Resources.hasNegative() {
		return SandboxSpec{}, fmt.Errorf("%w: resource limits cannot be negative", ErrInvalidSpec)
	}
	if spec.Resources.CPUMillicores > p.Limits.CPUMillicores ||
		spec.Resources.MemoryBytes > p.Limits.MemoryBytes ||
		spec.Resources.PIDsLimit > p.Limits.PIDsLimit {
		return SandboxSpec{}, fmt.Errorf("%w: resource limits exceed configured maximums", ErrPolicyViolation)
	}

	switch spec.Network {
	case "":
		spec.Network = NetworkDisabled
	case NetworkDisabled, NetworkRestricted:
	default:
		return SandboxSpec{}, fmt.Errorf("%w: invalid network policy", ErrInvalidSpec)
	}
	return spec, nil
}

func validImage(image string) bool {
	return image != "" && strings.IndexFunc(image, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) == -1
}

func (limits ResourceLimits) withDefaults(defaults ResourceLimits) ResourceLimits {
	if limits.CPUMillicores == 0 {
		limits.CPUMillicores = defaults.CPUMillicores
	}
	if limits.MemoryBytes == 0 {
		limits.MemoryBytes = defaults.MemoryBytes
	}
	if limits.PIDsLimit == 0 {
		limits.PIDsLimit = defaults.PIDsLimit
	}
	return limits
}

func (limits ResourceLimits) hasNegative() bool {
	return limits.CPUMillicores < 0 || limits.MemoryBytes < 0 || limits.PIDsLimit < 0
}

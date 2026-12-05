package sandbox

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Policy is trusted application configuration. Images are matched exactly.
// Each positive limit is both the default and the maximum for that resource.
// A zero limit leaves the resource unspecified when the caller also omits it.
type Policy struct {
	ApprovedImages []string
	Limits         ResourceLimits
}

func (p Policy) configured() (Policy, error) {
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

// Apply validates a create request and fills in policy defaults.
func (p Policy) Apply(spec SandboxSpec) (SandboxSpec, error) {
	if err := spec.validate(); err != nil {
		return SandboxSpec{}, err
	}
	if !slices.Contains(p.ApprovedImages, spec.Image) {
		return SandboxSpec{}, fmt.Errorf("%w: image is not approved", ErrPolicyViolation)
	}
	spec.Resources = spec.Resources.withDefaults(p.Limits)
	if (p.Limits.CPUMillicores > 0 && spec.Resources.CPUMillicores > p.Limits.CPUMillicores) ||
		(p.Limits.MemoryBytes > 0 && spec.Resources.MemoryBytes > p.Limits.MemoryBytes) ||
		(p.Limits.PIDsLimit > 0 && spec.Resources.PIDsLimit > p.Limits.PIDsLimit) {
		return SandboxSpec{}, fmt.Errorf("%w: resource limits exceed configured maximums", ErrPolicyViolation)
	}
	if spec.Network == "" {
		spec.Network = NetworkDisabled
	}
	return spec, nil
}

func (spec SandboxSpec) validate() error {
	if !identifier.MatchString(spec.ID) {
		return fmt.Errorf("%w: invalid sandbox ID", ErrInvalidSpec)
	}
	if !identifier.MatchString(spec.WorkspaceID) || !identifier.MatchString(spec.SessionID) {
		return fmt.Errorf("%w: invalid workspace or session ID", ErrInvalidSpec)
	}
	if spec.Generation <= 0 {
		return fmt.Errorf("%w: generation must be positive", ErrInvalidSpec)
	}
	if !validImage(spec.Image) {
		return fmt.Errorf("%w: invalid image reference", ErrInvalidSpec)
	}
	if !identifier.MatchString(spec.Storage.WorkspaceRef) || !identifier.MatchString(spec.Storage.SessionStateRef) {
		return fmt.Errorf("%w: invalid workspace or session storage reference", ErrInvalidSpec)
	}
	switch spec.Storage.Mode {
	case "":
	case ManagedDirectories:
		if !spec.HasManagedStorage() {
			return fmt.Errorf("%w: managed directory references must match workspace and session UUIDs", ErrInvalidSpec)
		}
	default:
		return fmt.Errorf("%w: unknown storage mode", ErrInvalidSpec)
	}
	if spec.Resources.hasNegative() {
		return fmt.Errorf("%w: resource limits cannot be negative", ErrInvalidSpec)
	}
	switch spec.Network {
	case "", NetworkDisabled, NetworkPrivate, NetworkRestricted:
		return nil
	default:
		return fmt.Errorf("%w: invalid network policy", ErrInvalidSpec)
	}
}

func (spec SandboxSpec) HasManagedStorage() bool {
	return spec.Storage.Mode == ManagedDirectories &&
		spec.Storage.WorkspaceRef == spec.WorkspaceID && spec.Storage.SessionStateRef == spec.SessionID &&
		canonicalUUID(spec.WorkspaceID) && canonicalUUID(spec.SessionID)
}

func canonicalUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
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

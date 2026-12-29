// Package secretstore provides universal, encrypted secret storage,
// hierarchical scoping, pluggable secret resolution, and output redaction for
// Mobius.
//
// Secrets can be stored at user, project, or session scope, sealed at rest with
// AES-256-GCM using an HKDF-derived key and row-bound associated data. A
// Registry composes the persistent Store with dynamic Sources (such as Git
// provider tokens or future external secret managers) to produce an injection
// Bundle and a Redactor for sandbox execution.
package secretstore

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	// MaxNameLength is the maximum length of a secret environment variable name.
	MaxNameLength = 128
	// MaxValueBytes is the maximum byte length of a stored secret value (64 KiB).
	MaxValueBytes = 64 << 10
	// MaxDescriptionLength is the maximum rune length of a secret description.
	MaxDescriptionLength = 500
	// MaxScopeIDLength bounds project and session scope identifiers.
	MaxScopeIDLength = 128
)

var (
	ErrNotFound     = errors.New("secret not found")
	ErrInvalidKey   = errors.New("secret store requires at least 32 bytes of key material")
	ErrInvalidOwner = errors.New("secret owner is required")
	ErrInvalidScope = errors.New("invalid secret scope")
	ErrInvalidName  = errors.New("secret name must be an uppercase environment variable identifier")
	ErrReservedName = errors.New("secret name is reserved by the runtime")
	ErrInvalidValue = errors.New("secret value must be non-empty, valid UTF-8 without NUL bytes, and within size limits")
	ErrManaged      = errors.New("secret is managed by the server environment")
)

// Scope identifies the level at which a secret is attached.
// Resolution precedence is ScopeUser < ScopeProject < ScopeSession.
type Scope string

const (
	ScopeUser    Scope = "user"
	ScopeProject Scope = "project"
	ScopeSession Scope = "session"
)

// Valid reports whether s is a supported secret scope.
func (s Scope) Valid() bool {
	return s == ScopeUser || s == ScopeProject || s == ScopeSession
}

// ScopeTarget identifies a single owner and scope bucket.
type ScopeTarget struct {
	OwnerID uuid.UUID
	Scope   Scope
	// ScopeID is empty for ScopeUser and required for ScopeProject and ScopeSession.
	ScopeID string
}

// UserScope returns a ScopeTarget for an owner's account-wide secrets.
func UserScope(owner uuid.UUID) ScopeTarget {
	return ScopeTarget{OwnerID: owner, Scope: ScopeUser}
}

// ProjectScope returns a ScopeTarget for a project's secrets.
func ProjectScope(owner uuid.UUID, projectID string) ScopeTarget {
	return ScopeTarget{OwnerID: owner, Scope: ScopeProject, ScopeID: projectID}
}

// SessionScope returns a ScopeTarget for a session's secrets.
func SessionScope(owner uuid.UUID, sessionID string) ScopeTarget {
	return ScopeTarget{OwnerID: owner, Scope: ScopeSession, ScopeID: sessionID}
}

// Validate checks that the target's owner, scope, and scope ID are consistent.
func (t ScopeTarget) Validate() error {
	if t.OwnerID == uuid.Nil {
		return ErrInvalidOwner
	}
	if !t.Scope.Valid() {
		return ErrInvalidScope
	}
	switch t.Scope {
	case ScopeUser:
		if t.ScopeID != "" {
			return fmt.Errorf("%w: user scope must not have a scope ID", ErrInvalidScope)
		}
	case ScopeProject, ScopeSession:
		id := strings.TrimSpace(t.ScopeID)
		if id == "" || id != t.ScopeID || len(id) > MaxScopeIDLength || strings.ContainsRune(id, '\x00') {
			return fmt.Errorf("%w: %s scope requires a valid scope ID", ErrInvalidScope, t.Scope)
		}
	}
	return nil
}

// Metadata describes a stored secret without exposing its plaintext value.
// It is safe to return to UI templates, APIs, and logs.
type Metadata struct {
	OwnerID     uuid.UUID
	Scope       Scope
	ScopeID     string
	Name        string
	Description string
	Hint        string
	Managed     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Secret combines Metadata with the decrypted plaintext value.
// Its String and GoString methods mask Value to prevent accidental logging.
type Secret struct {
	Metadata
	Value string
}

func (s Secret) String() string {
	return fmt.Sprintf("Secret{Scope:%s ScopeID:%q Name:%q Value:%s}", s.Scope, s.ScopeID, s.Name, Redacted)
}

func (s Secret) GoString() string { return s.String() }

// SetInput creates or replaces one secret in a ScopeTarget.
type SetInput struct {
	OwnerID     uuid.UUID
	Scope       Scope
	ScopeID     string
	Name        string
	Value       string
	Description string
	// Managed marks a secret synced from the server environment. Managed
	// secrets cannot be overwritten or deleted by non-managed calls.
	Managed bool
}

func (in SetInput) target() ScopeTarget {
	return ScopeTarget{OwnerID: in.OwnerID, Scope: in.Scope, ScopeID: in.ScopeID}
}

// reservedNames are environment variables controlled by the sandbox runtime,
// dynamic linker, Git plumbing, or harness configuration. Rejecting them keeps
// user or provider secrets from hijacking container execution.
var reservedNames = map[string]struct{}{
	"PATH":                              {},
	"HOME":                              {},
	"TMPDIR":                            {},
	"USER":                              {},
	"LOGNAME":                           {},
	"SHELL":                             {},
	"PWD":                               {},
	"TERM":                              {},
	"LANG":                              {},
	"LC_ALL":                            {},
	"IFS":                               {},
	"LD_PRELOAD":                        {},
	"LD_LIBRARY_PATH":                   {},
	"LD_AUDIT":                          {},
	"DYLD_INSERT_LIBRARIES":             {},
	"DYLD_LIBRARY_PATH":                 {},
	"ENV":                               {},
	"BASH_ENV":                          {},
	"PROMPT_COMMAND":                    {},
	"GIT_ASKPASS":                       {},
	"GIT_EXEC_PATH":                     {},
	"GIT_SSH":                           {},
	"GIT_SSH_COMMAND":                   {},
	"GIT_CONFIG_COUNT":                  {},
	"GIT_CONFIG_GLOBAL":                 {},
	"GIT_CONFIG_SYSTEM":                 {},
	"GIT_DIR":                           {},
	"GIT_WORK_TREE":                     {},
	"GIT_INDEX_FILE":                    {},
	"GIT_TERMINAL_PROMPT":               {},
	"MOBIUS_MODEL_KEY":                  {},
	"MOBIUS_SECRET_TOKEN":               {},
	"MOBIUS_GIT_AUTH_USER":              {},
	"MOBIUS_GIT_TOKEN_ENV":              {},
	"OPENCODE_CONFIG":                   {},
	"BUN_RUNTIME_TRANSPILER_CACHE_PATH": {},
	// The Antigravity CLI keeps its sign-in in files and never updates itself.
	"AGY_CLI_FORCE_FILE_TOKEN_STORAGE": {},
	"AGY_ACP_FORCE_FILE_STORAGE":       {},
	"AGY_CLI_DISABLE_AUTO_UPDATE":      {},
	"MOBIUS_ANTIGRAVITY_HOME":          {},
	// The Codex ACP adapter reads its configuration, login and executable
	// from these.
	"CODEX_HOME":           {},
	"CODEX_CONFIG":         {},
	"CODEX_API_KEY":        {},
	"CODEX_PATH":           {},
	"DEFAULT_AUTH_REQUEST": {},
	"INITIAL_AGENT_MODE":   {},
	"MODEL_PROVIDER":       {},
	// The Claude Code ACP adapter reads its configuration, credentials,
	// model routing and executable from these.
	"ANTHROPIC_API_KEY":                        {},
	"ANTHROPIC_BASE_URL":                       {},
	"ANTHROPIC_MODEL":                          {},
	"ANTHROPIC_CUSTOM_MODEL_OPTION":            {},
	"CLAUDE_CONFIG_DIR":                        {},
	"CLAUDE_SECURESTORAGE_CONFIG_DIR":          {},
	"CLAUDE_CODE_EXECUTABLE":                   {},
	"CLAUDE_AGENT_ACP_PROTOCOL":                {},
	"CLAUDE_MODEL_CONFIG":                      {},
	"CLAUDE_CODE_USE_BEDROCK":                  {},
	"CLAUDE_CODE_USE_VERTEX":                   {},
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": {},
	"DISABLE_AUTOUPDATER":                      {},
	"DISABLE_TELEMETRY":                        {},
}

// ValidateName verifies that name is a valid, non-reserved uppercase POSIX
// environment variable identifier.
func ValidateName(name string) error {
	if !ValidName(name) {
		return ErrInvalidName
	}
	if IsReservedName(name) {
		return fmt.Errorf("%w: %s", ErrReservedName, name)
	}
	return nil
}

// ValidName reports whether name matches ^[A-Z_][A-Z0-9_]{0,127}$.
func ValidName(name string) bool {
	if len(name) == 0 || len(name) > MaxNameLength {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isUpper := c >= 'A' && c <= 'Z'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isUpper && c != '_' {
			return false
		}
		if !isUpper && !isDigit && c != '_' {
			return false
		}
	}
	return true
}

// IsReservedName reports whether name is reserved by the sandbox runtime.
func IsReservedName(name string) bool {
	_, ok := reservedNames[name]
	return ok
}

// ValidateValue verifies that value is non-empty, valid UTF-8, free of NUL
// bytes, and within MaxValueBytes.
func ValidateValue(value string) error {
	if value == "" || len(value) > MaxValueBytes || !utf8.ValidString(value) || strings.ContainsRune(value, '\x00') {
		return ErrInvalidValue
	}
	return nil
}

func normalizeDescription(desc string) string {
	desc = strings.TrimSpace(desc)
	if utf8.RuneCountInString(desc) <= MaxDescriptionLength {
		return desc
	}
	runes := []rune(desc)
	return string(runes[:MaxDescriptionLength])
}

// Hint returns a safe, non-sensitive suffix hint for displaying a saved secret
// in the UI. Short values are masked completely so the hint never reveals the
// majority of a secret.
func Hint(value string) string {
	if len(value) < 8 {
		return "••••"
	}
	return "…" + value[len(value)-4:]
}

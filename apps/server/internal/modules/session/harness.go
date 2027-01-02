package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/harnessconfig"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// Harness kinds a session can run. A session picks one when it is created
// and keeps it: each harness keeps its own conversation memory, which the
// other cannot load.
const (
	HarnessOpenCode    = protocol.HarnessOpenCode
	HarnessCodex       = protocol.HarnessCodex
	HarnessClaude      = protocol.HarnessClaude
	HarnessAntigravity = protocol.HarnessAntigravity
)

// HarnessKinds lists every harness kind, in the order pickers show them.
var HarnessKinds = []string{HarnessOpenCode, HarnessCodex, HarnessClaude, HarnessAntigravity}

// DefaultHarness is the harness of an account that has not chosen one.
const DefaultHarness = HarnessOpenCode

// ValidHarness reports whether kind names a harness a session can run.
func ValidHarness(kind string) bool { return slices.Contains(HarnessKinds, kind) }

// HarnessLabel returns the display name of a harness kind.
func HarnessLabel(kind string) string {
	switch kind {
	case HarnessOpenCode:
		return "OpenCode"
	case HarnessCodex:
		return "Codex"
	case HarnessClaude:
		return "Claude Code"
	case HarnessAntigravity:
		return "Antigravity"
	}
	return kind
}

// Harness turns a session's LLM profile into what the sandbox runner needs to
// start one harness. The profile is Mobius's own: the harness never sees it,
// only the model, configuration and key built from it.
type Harness interface {
	// Supports returns why the harness cannot run the profile on the
	// connection, or nil. It needs no credential.
	Supports(connection llm.ConnectionMetadata, profile llm.Profile) error
	// Approves returns why the harness cannot run with the approval policy,
	// or nil.
	Approves(approval Approval) error
	// Launch returns the start request for a session running on the profile,
	// without the session ID. An error explains why the profile cannot run.
	Launch(profile llm.ResolvedProfile, opts LaunchOptions) (protocol.StartRequest, error)
}

// LaunchOptions are the session settings a harness launch carries besides
// the profile.
type LaunchOptions struct {
	Approval Approval
}

// Harnesses returns the built-in harnesses by kind.
func Harnesses() map[string]Harness {
	return map[string]Harness{
		HarnessOpenCode:    OpenCode{},
		HarnessCodex:       Codex{},
		HarnessClaude:      Claude{},
		HarnessAntigravity: Antigravity{},
	}
}

// SupportsProfile reports whether a session on the harness kind can run the
// profile on the connection. API and dashboard pickers use it to offer only
// the profiles a session can switch to.
func SupportsProfile(kind string, connection llm.ConnectionMetadata, profile llm.Profile) bool {
	h, ok := Harnesses()[kind]
	return ok && h.Supports(connection, profile) == nil
}

// ProfileHarnesses lists the harness kinds that can run the profile.
func ProfileHarnesses(connection llm.ConnectionMetadata, profile llm.Profile) []string {
	var out []string
	for _, kind := range HarnessKinds {
		if SupportsProfile(kind, connection, profile) {
			out = append(out, kind)
		}
	}
	return out
}

// OpenCode runs sessions as the "mobius" OpenCode agent. Tools outside the
// agent's list are denied, including directories outside the session workspace.
type OpenCode struct{}

func (OpenCode) Supports(c llm.ConnectionMetadata, _ llm.Profile) error {
	if c.AuthType == llm.AuthOAuth {
		return errors.New("OpenCode cannot use sign-in connections")
	}
	switch c.Provider {
	case "openai", "anthropic", "openrouter", "gemini", llm.ProviderOpenAICompatible, llm.ProviderOllama:
		return nil
	}
	return errors.New("OpenCode does not support this provider")
}

func (OpenCode) Approves(Approval) error { return nil }

func (OpenCode) Launch(profile llm.ResolvedProfile, opts LaunchOptions) (protocol.StartRequest, error) {
	a := harnessconfig.Default()
	if opts.Approval == ApprovalAsk {
		a.Ask = []string{"shell", "edit"}
	}
	config, provider, err := harnessconfig.Config(profile, a)
	if err != nil {
		return protocol.StartRequest{}, err
	}
	return protocol.StartRequest{
		Harness: protocol.HarnessOpenCode, Model: provider + "/" + profile.Profile.Model, Agent: a.Name,
		Config: config, Key: profile.Connection.APIKey,
	}, nil
}

// Codex runs sessions with the Codex ACP adapter on an OpenAI API key.
//
// Codex's own filesystem sandbox needs bubblewrap, which cannot create
// namespaces inside the session container, so Codex runs in its full access
// mode and the container is the isolation boundary. For the same reason it
// cannot ask before acting, and supports only the auto approval policy.
type Codex struct{}

// codexMode is the Codex ACP adapter's mode with no approvals and no Codex
// sandbox.
const codexMode = "agent-full-access"

func (Codex) Supports(c llm.ConnectionMetadata, p llm.Profile) error {
	if c.Provider != "openai" || c.AuthType != llm.AuthAPIKey {
		return errors.New("Codex runs on OpenAI API key connections only")
	}
	if p.Temperature != nil || p.MaxOutputTokens != 0 {
		return errors.New("Codex uses the model's default temperature and output limit; clear them in the profile")
	}
	return nil
}

func (Codex) Approves(a Approval) error {
	if a == ApprovalAsk {
		return errors.New("Codex sessions cannot ask before acting; use the auto approval policy")
	}
	return nil
}

func (c Codex) Launch(profile llm.ResolvedProfile, opts LaunchOptions) (protocol.StartRequest, error) {
	if err := c.Supports(profile.Connection.Metadata, profile.Profile); err != nil {
		return protocol.StartRequest{}, err
	}
	if err := c.Approves(opts.Approval); err != nil {
		return protocol.StartRequest{}, err
	}
	config, err := CodexConfig(profile.Profile)
	if err != nil {
		return protocol.StartRequest{}, err
	}
	return protocol.StartRequest{
		Harness: protocol.HarnessCodex, Model: profile.Profile.Model, Agent: codexMode,
		Config: config, Key: profile.Connection.APIKey,
	}, nil
}

// CodexConfig returns the Codex configuration the adapter merges into each
// session, as JSON for CODEX_CONFIG. The key is never part of it.
//
// The model is set here as well as through the session's model option:
// Codex accepts a model outside its own catalog only from configuration.
func CodexConfig(p llm.Profile) ([]byte, error) {
	config := map[string]any{
		"model":                       p.Model,
		"developer_instructions":      harnessconfig.SystemPrompt(),
		"approval_policy":             "never",
		"sandbox_mode":                "danger-full-access",
		"check_for_update_on_startup": false,
		// Keep the login in memory; the runner also removes any file Codex writes.
		"cli_auth_credentials_store": "ephemeral",
		// Commands keep the session's secrets, such as GITHUB_TOKEN for git
		// push, as OpenCode's do, but never the adapter's own settings.
		"shell_environment_policy": map[string]any{
			"inherit":                 "all",
			"ignore_default_excludes": true,
			"exclude":                 []string{"CODEX_API_KEY", "CODEX_CONFIG", "DEFAULT_AUTH_REQUEST"},
		},
	}
	if p.Thinking != "" {
		config["model_reasoning_effort"] = p.Thinking
	}
	data, err := json.Marshal(config)
	if err != nil {
		return nil, fmt.Errorf("encode Codex configuration: %w", err)
	}
	return data, nil
}

// Claude runs sessions with the Claude Code ACP adapter on an Anthropic API
// key or a Claude subscription the CLI is signed in to. In auto approval mode it runs in bypassPermissions (the non-root
// session container is the isolation boundary); in ask approval mode it runs
// in default mode and forwards permission requests over ACP.
type Claude struct{}

const (
	claudeModeAuto = "bypassPermissions"
	claudeModeAsk  = "default"
)

func claudeMode(a Approval) string {
	if a == ApprovalAsk {
		return claudeModeAsk
	}
	return claudeModeAuto
}

func (Claude) Supports(c llm.ConnectionMetadata, p llm.Profile) error {
	if (c.Provider != "anthropic" || c.AuthType != llm.AuthAPIKey) && c.Provider != llm.ProviderClaude {
		return errors.New("Claude Code runs on Anthropic API key and Claude subscription connections only")
	}
	if p.Temperature != nil || p.MaxOutputTokens != 0 {
		return errors.New("Claude Code uses the model's default temperature and output limit; clear them in the profile")
	}
	return nil
}

func (Claude) Approves(Approval) error { return nil }

func (c Claude) Launch(profile llm.ResolvedProfile, opts LaunchOptions) (protocol.StartRequest, error) {
	if err := c.Supports(profile.Connection.Metadata, profile.Profile); err != nil {
		return protocol.StartRequest{}, err
	}
	if err := c.Approves(opts.Approval); err != nil {
		return protocol.StartRequest{}, err
	}
	mode := claudeMode(opts.Approval)
	config, err := ClaudeConfig(profile.Profile, mode)
	if err != nil {
		return protocol.StartRequest{}, err
	}
	launch := protocol.StartRequest{
		Harness: protocol.HarnessClaude, Model: profile.Profile.Model, Agent: mode,
		Config: config, Key: profile.Connection.APIKey,
	}
	if profile.Connection.Metadata.AuthType == llm.AuthCLI {
		launch.Login = profile.Connection.Metadata.ID
	}
	return launch, nil
}

// ClaudeConfig returns the Claude Code settings and instructions bundle for
// the runner's Claude adapter. The key is never part of it.
func ClaudeConfig(p llm.Profile, mode string) ([]byte, error) {
	settings := map[string]any{
		"permissions":             map[string]any{"defaultMode": mode},
		"promptSuggestionEnabled": false,
	}
	if p.Thinking != "" {
		settings["effortLevel"] = p.Thinking
	}
	data, err := json.Marshal(map[string]any{
		"settings":     settings,
		"instructions": harnessconfig.SystemPrompt(),
	})
	if err != nil {
		return nil, fmt.Errorf("encode Claude configuration: %w", err)
	}
	return data, nil
}

// Antigravity runs sessions with the Antigravity CLI's own ACP server on a
// Google account the CLI is signed in to or a Gemini API key.
type Antigravity struct{}

// antigravityMode is the CLI's mode that asks before acting. Auto approval
// keeps it and starts the CLI with permission prompts off, because the CLI's
// own automatic mode needs an OS sandbox the session container does not allow.
const antigravityMode = "default"

func (Antigravity) Supports(c llm.ConnectionMetadata, p llm.Profile) error {
	switch {
	case c.Provider == llm.ProviderAntigravity:
	case c.Provider == "gemini" && c.AuthType == llm.AuthAPIKey:
		if !slices.Contains(llm.AntigravityModels(), p.Model) {
			return errors.New("Antigravity does not offer this Gemini model")
		}
	default:
		return errors.New("Antigravity runs on Antigravity subscription and Gemini API key connections only")
	}
	if p.Temperature != nil || p.MaxOutputTokens != 0 {
		return errors.New("Antigravity uses the model's default temperature and output limit; clear them in the profile")
	}
	return nil
}

func (Antigravity) Approves(Approval) error { return nil }

func (a Antigravity) Launch(profile llm.ResolvedProfile, opts LaunchOptions) (protocol.StartRequest, error) {
	if err := a.Supports(profile.Connection.Metadata, profile.Profile); err != nil {
		return protocol.StartRequest{}, err
	}
	config, err := json.Marshal(protocol.AntigravityConfig{
		Instructions:    harnessconfig.SystemPrompt(),
		Thinking:        profile.Profile.Thinking,
		SkipPermissions: opts.Approval != ApprovalAsk,
	})
	if err != nil {
		return protocol.StartRequest{}, fmt.Errorf("encode Antigravity configuration: %w", err)
	}
	launch := protocol.StartRequest{
		Harness: protocol.HarnessAntigravity, Model: profile.Profile.Model, Agent: antigravityMode,
		Config: config, Key: profile.Connection.APIKey,
	}
	if profile.Connection.Metadata.AuthType == llm.AuthCLI {
		launch.Login = profile.Connection.Metadata.ID
	}
	return launch, nil
}

// CheckRequest returns the start request that checks a new version of a
// harness: the one a session in auto approval mode sends, for a sample profile
// and a key that is not valid. The check sends no prompt.
func CheckRequest(kind string) (protocol.StartRequest, error) {
	h, ok := Harnesses()[kind]
	if !ok {
		return protocol.StartRequest{}, fmt.Errorf("unknown harness %q", kind)
	}
	provider, model := "openai", "gpt-5"
	switch kind {
	case HarnessClaude:
		provider, model = "anthropic", "claude-sonnet-5-6"
	case HarnessAntigravity:
		provider, model = "gemini", "gemini-3.8-flash"
	}
	return h.Launch(llm.ResolvedProfile{
		Profile:    llm.Profile{Model: model},
		Connection: llm.Connection{Metadata: llm.ConnectionMetadata{Provider: provider, AuthType: llm.AuthAPIKey}, APIKey: "mobius-harness-check"},
	}, LaunchOptions{Approval: ApprovalAuto})
}

// liveSwitch reports whether a running harness started with from can move to
// to by switching its model, without starting again.
func liveSwitch(from, to protocol.StartRequest) bool {
	return from.Harness == to.Harness && from.Agent == to.Agent && from.Key == to.Key && from.Login == to.Login &&
		string(from.Config) == string(to.Config)
}

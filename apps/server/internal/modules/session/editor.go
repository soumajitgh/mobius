package session

import (
	"context"
	"fmt"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/editor"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/harnessconfig"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// EditorGrace is how long an OpenVSCode Server instance stays running inside
// a session container with no active proxy connections.
const EditorGrace = editor.DefaultGrace

// EditorTunnel multiplexes HTTP and WebSocket connections from the Go server
// into a session container's OpenVSCode Server over a single docker exec pipe.
type EditorTunnel = editor.Tunnel

// OpenEditor returns a live EditorTunnel for a ready session, starting
// OpenVSCode Server inside the sandbox if needed.
func (m *Manager) OpenEditor(ctx context.Context, sessionID, basePath string) (*EditorTunnel, error) {
	if basePath == "" {
		return nil, fmt.Errorf("%w: editor base path is required", ErrInvalid)
	}
	s, err := m.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if s.Status != Ready {
		return nil, ErrNotReady
	}
	return m.editor.Open(ctx, s.ProjectID, s.ID, basePath, func(ctx context.Context) (*protocol.EditorHarnessEnv, func()) {
		return m.editorHarnessEnv(ctx, *s)
	})
}

func (m *Manager) closeEditor(sessionID string) {
	m.editor.CloseSession(sessionID)
}

// editorHarnessEnv resolves the session's LLM profile, harness configs, runtime
// secrets, and Git auth so OpenCode, Codex, Claude Code, Antigravity, and Git
// are ready to use inside the web editor without extra login prompts. Call
// release when the editor ends: its terminals run the harness versions in
// Versions until then.
func (m *Manager) editorHarnessEnv(ctx context.Context, s Session) (env *protocol.EditorHarnessEnv, release func()) {
	env = &protocol.EditorHarnessEnv{Harness: s.Harness, Versions: map[string]string{}}
	var releases []func()
	for _, kind := range HarnessKinds {
		version, release := m.versions.Acquire(kind)
		releases = append(releases, release)
		if version != "" {
			env.Versions[kind] = version
		}
	}
	release = func() {
		for _, f := range releases {
			f()
		}
	}
	if m.profiles != nil && s.ProfileID != "" {
		profile, err := m.profiles.ResolveProfile(ctx, s.OwnerID, s.ProfileID)
		if err != nil {
			m.logger.Warnw("resolve editor llm profile", "session", s.ID, "profile", s.ProfileID, "error", err)
		} else {
			env.Provider = profile.Connection.Metadata.Provider
			env.Model = profile.Profile.Model
			env.Key = profile.Connection.APIKey

			if OpenCode.Supports(OpenCode{}, profile.Connection.Metadata, profile.Profile) == nil {
				a := harnessconfig.Default()
				if s.Approval == ApprovalAsk {
					a.Ask = []string{"shell", "edit"}
				}
				if cfg, _, err := harnessconfig.Config(profile, a); err == nil {
					env.OpenCodeConfig = cfg
				}
			}
			if profile.Connection.Metadata.Provider == "openai" && profile.Connection.APIKey != "" {
				if cfg, err := CodexConfig(profile.Profile); err == nil {
					env.CodexConfig = cfg
				}
			}
			if profile.Connection.Metadata.AuthType == llm.AuthCLI {
				env.Login = profile.Connection.Metadata.ID
				env.LoginHarness = HarnessClaude
				if profile.Connection.Metadata.Provider == llm.ProviderAntigravity {
					env.LoginHarness = HarnessAntigravity
				}
			}
			if profile.Connection.Metadata.Provider == llm.ProviderClaude || profile.Connection.Metadata.Provider == "anthropic" && profile.Connection.APIKey != "" {
				if cfg, err := ClaudeConfig(profile.Profile, claudeMode(s.Approval)); err == nil {
					env.ClaudeConfig = cfg
				}
			}
		}
	}

	var secretReq protocol.StartRequest
	m.attachSecrets(ctx, s, &secretReq)
	env.Secrets = secretReq.Secrets
	env.GitUser = secretReq.GitUser
	env.GitAuth = secretReq.GitAuth

	if env.Key == "" && len(env.OpenCodeConfig) == 0 && len(env.Secrets) == 0 && env.GitUser == nil && env.GitAuth == nil && len(env.Versions) == 0 {
		return nil, release
	}
	return env, release
}

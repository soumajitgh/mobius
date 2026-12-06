package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/agent"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
	sandboxsqlite "github.com/soumajitgh/mobius/server/internal/sandbox/sqlite"
	"github.com/soumajitgh/mobius/server/internal/session"
	sessionsqlite "github.com/soumajitgh/mobius/server/internal/session/sqlite"
	"github.com/soumajitgh/mobius/server/internal/turn"
	turnsqlite "github.com/soumajitgh/mobius/server/internal/turn/sqlite"
	"github.com/soumajitgh/mobius/server/internal/workspace"
	workspacesqlite "github.com/soumajitgh/mobius/server/internal/workspace/sqlite"
	"github.com/soumajitgh/mobius/server/runner/agent/opencode"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	dockerProvider    = "docker"
	deploymentEnv     = "MOBIUS_SANDBOX_DEPLOYMENT_ID"
	hostDataDirEnv    = "MOBIUS_SANDBOX_HOST_DATA_DIR"
	profileEnabledEnv = "MOBIUS_SANDBOX_DEFAULT_PROFILE_ENABLED"
)

type managedProvider interface {
	sandbox.RecordedRunnerProvider
	InspectAllocation(context.Context, sandbox.SandboxSpec) (*sandbox.Runtime, error)
	Close() error
}

type Projects struct {
	Workspaces  *workspace.Service
	Sessions    *session.Service
	Turns       *turn.Service
	Allocations *Allocations
}

func NewProjects(db *gorm.DB, dataDir string, lookup func(string) (string, bool), logger *zap.SugaredLogger) *Projects {
	settings := projectSettings{dataDir: dataDir, lookup: lookup}
	workspaces := workspace.New(workspacesqlite.New(db))
	sessions := session.New(sessionsqlite.New(db), func(provider, profile string) error {
		_, _, err := settings.profile(provider, profile)
		return err
	})
	allocations := &Allocations{
		workspaces: workspaces, sessions: sessions, store: sandboxsqlite.New(db), settings: settings,
		open: func(ctx context.Context, cfg config.DockerSandbox) (managedProvider, error) {
			return docker.New(ctx, cfg)
		},
		logger: logger,
	}
	return &Projects{
		Workspaces: workspaces, Sessions: sessions, Turns: turn.New(turnsqlite.New(db)), Allocations: allocations,
	}
}

type projectSettings struct {
	dataDir string
	lookup  func(string) (string, bool)
}

func (s projectSettings) dockerConfig(requireDeployment bool) (config.DockerSandbox, error) {
	cfg, err := config.LoadDockerSandbox(func(key string) (string, bool) {
		value, ok := s.lookup(key)
		// Metadata can be created before an operator configures a Docker deployment.
		if key == deploymentEnv && !ok && !requireDeployment {
			return "mobius", true
		}
		return value, ok
	})
	if err != nil {
		return config.DockerSandbox{}, err
	}
	cfg.ManagedStorageRoot = s.dataDir
	if host, ok := s.lookup(hostDataDirEnv); ok {
		if host == "" {
			return config.DockerSandbox{}, fmt.Errorf("%s must be an absolute directory path", hostDataDirEnv)
		}
		cfg.ManagedStorageRoot = host
	}
	return cfg, cfg.Validate()
}

func (s projectSettings) profile(provider, id string) (sandbox.ProfileSnapshot, config.DockerSandbox, error) {
	var empty config.DockerSandbox
	if id != session.DefaultProfile {
		return sandbox.ProfileSnapshot{}, empty, fmt.Errorf("%w: unknown sandbox profile", sandbox.ErrInvalidSpec)
	}
	if raw, ok := s.lookup(profileEnabledEnv); ok {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return sandbox.ProfileSnapshot{}, empty, fmt.Errorf("%s must be a boolean", profileEnabledEnv)
		}
		if !enabled {
			return sandbox.ProfileSnapshot{}, empty, fmt.Errorf("%w: sandbox profile is disabled", sandbox.ErrUnsupported)
		}
	}
	images := agent.LoadImages(s.lookup)
	spec, err := images.Resolve(provider, sandbox.SandboxSpec{})
	if err != nil {
		return sandbox.ProfileSnapshot{}, empty, fmt.Errorf("%w: %w", sandbox.ErrUnsupported, err)
	}
	cfg, err := s.dockerConfig(false)
	if err != nil {
		return sandbox.ProfileSnapshot{}, empty, err
	}
	return sandbox.ProfileSnapshot{
		Version: 1, ID: id, Image: spec.Image, Resources: cfg.Limits, Network: sandbox.NetworkPrivate,
		StorageMode: sandbox.ManagedDirectories, DeploymentID: cfg.DeploymentID, Platform: cfg.Platform, Nofile: cfg.Nofile,
		StopGrace: cfg.StopGrace, CredentialSource: "deployment_env",
	}, cfg, nil
}

func (s projectSettings) runnerConfig(cfg config.DockerSandbox) (config.DockerSandbox, error) {
	if value, _ := s.lookup(deploymentEnv); value == "" {
		return config.DockerSandbox{}, fmt.Errorf("%s is required to allocate a sandbox", deploymentEnv)
	}
	baseURL, _ := s.lookup(opencode.ModelBaseURLEnv)
	model, _ := s.lookup(opencode.ModelIDEnv)
	key, _ := s.lookup(opencode.ModelKeyEnv)
	if err := (opencode.Config{ModelBaseURL: baseURL, ModelID: model, ModelKey: key}).ValidateModel(true); err != nil {
		return config.DockerSandbox{}, err
	}
	return agent.LoadImages(s.lookup).ConfigureDocker(cfg, s.lookup)
}

type PreparedSession struct {
	Session         session.Session
	Workspace       workspace.Workspace
	WorkspaceDir    string
	SessionDir      string
	SandboxProvider string
	Profile         sandbox.ProfileSnapshot
}

func (a *Allocations) Prepare(ctx context.Context, owner, sessionID uuid.UUID) (PreparedSession, error) {
	prepared, _, err := a.prepare(ctx, owner, sessionID)
	return prepared, err
}

func (a *Allocations) prepare(ctx context.Context, owner, sessionID uuid.UUID) (PreparedSession, config.DockerSandbox, error) {
	record, err := a.sessions.GetForUser(ctx, owner, sessionID)
	if err != nil {
		return PreparedSession{}, config.DockerSandbox{}, err
	}
	project, err := a.workspaces.GetForUser(ctx, owner, record.WorkspaceID)
	if err != nil {
		return PreparedSession{}, config.DockerSandbox{}, err
	}
	profile, cfg, err := a.settings.profile(record.Provider, record.SandboxProfileID)
	if err != nil {
		return PreparedSession{}, config.DockerSandbox{}, err
	}
	cfg, err = a.settings.runnerConfig(cfg)
	if err != nil {
		return PreparedSession{}, config.DockerSandbox{}, err
	}
	return PreparedSession{
		Session: record, Workspace: project, SandboxProvider: dockerProvider, Profile: profile,
		WorkspaceDir: filepath.Join(a.settings.dataDir, "workspaces", project.ID.String()),
		SessionDir:   filepath.Join(a.settings.dataDir, "sessions", record.ID.String()),
	}, cfg, nil
}

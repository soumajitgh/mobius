package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/llm/filestore"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
	"github.com/soumajitgh/mobius/server/migrations"
)

func runProject(command string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	var create project.CreateRequest
	id := ""
	if command == "create-project" {
		flags.StringVar(&create.Name, "name", "", "project name")
		flags.StringVar(&create.RepositoryURL, "repository", "", "HTTPS Git URL (empty initializes a repository)")
		flags.StringVar(&create.DefaultBranch, "branch", "", "branch to check out")
		flags.StringVar(&create.Description, "description", "", "project description")
		flags.StringVar(&create.SetupInstructions, "setup", "", "development setup instructions")
	} else {
		flags.StringVar(&id, "project", "", "existing project ID")
	}
	profile := flags.String("profile", "", "owner's LLM profile ID")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || !llm.ValidID(*profile) || (command == "provision-project" && id == "") {
		flags.Usage()
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := provisionProject(ctx, create, id, *profile); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
func provisionProject(ctx context.Context, create project.CreateRequest, id, profile string) error {
	if err := config.LoadDotEnv(); err != nil {
		return err
	}
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return err
	}
	if !cfg.SandboxEnabled {
		return errors.New("set MOBIUS_SANDBOX_ENABLED=true to provision a project")
	}
	db, err := database.OpenSQLite(ctx, cfg.DataDir.DatabasePath())
	if err != nil {
		return err
	}
	defer db.Pool.Close()
	migration, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		return err
	}
	if _, err = migration.Up(ctx); err != nil {
		return err
	}
	owner, err := identitysqlite.New(db.DB).Owner(ctx)
	if err != nil {
		return fmt.Errorf("resolve onboarded Mobius owner: %w", err)
	}
	profiles, err := filestore.New(cfg.DataDir.LLMStorePath(), cfg.Secret)
	if err != nil {
		return err
	}
	projects, err := project.New(ctx, db.Pool, cfg.DataDir.ProjectsPath())
	if err != nil {
		return err
	}
	engine, err := docker.New(ctx)
	if err != nil {
		return err
	}
	defer engine.Close()
	ws, err := project.NewWorkspace(cfg.DataDir.ProjectsPath())
	if err != nil {
		return err
	}
	life, err := sandbox.New(db.Pool, ws, engine, cfg.SandboxLimits)
	if err != nil {
		return err
	}
	if id == "" {
		p, err := projects.Create(ctx, create)
		if err != nil {
			return err
		}
		id = p.ID
		fmt.Fprintln(os.Stdout, "Project", id)
	}
	git, err := gitprovider.New(db.Pool, cfg.Secret, nil)
	if err != nil {
		return err
	}
	// The filestore resolves the existing owner-scoped secret without initiating OAuth.
	p := sandbox.Provisioner{Lifecycle: life, Projects: projects, Profiles: llm.NewService(profiles, nil, nil), Git: git}
	s, err := p.Provision(ctx, sandbox.ProvisionRequest{ProjectID: id, ProfileID: profile, Owner: owner.ID})
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, s.ImageTag, s.ImageID)
	return nil
}

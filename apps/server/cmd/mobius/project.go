package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/config"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/migrations"
)

// runCreateProject registers a project. Its sessions clone the repository
// when they start.
func runCreateProject(args []string) int {
	flags := flag.NewFlagSet("create-project", flag.ContinueOnError)
	var create project.CreateRequest
	flags.StringVar(&create.Name, "name", "", "project name")
	flags.StringVar(&create.RepositoryURL, "repository", "", "HTTPS Git URL (empty starts sessions in an empty repository)")
	flags.StringVar(&create.DefaultBranch, "branch", "", "branch sessions start from")
	flags.StringVar(&create.Description, "description", "", "project description")
	flags.StringVar(&create.SetupInstructions, "setup", "", "development setup instructions")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := createProject(ctx, create); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func createProject(ctx context.Context, create project.CreateRequest) error {
	if err := config.LoadDotEnv(); err != nil {
		return err
	}
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return err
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
	projects, err := project.New(ctx, db.DB, cfg.DataDir.ProjectsPath())
	if err != nil {
		return err
	}
	p, err := projects.Create(ctx, create)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "Project", p.ID)
	return nil
}

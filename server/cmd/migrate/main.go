package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path"
	"syscall"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
)

func main() {
	dir := flag.String("dir", "migrations", "directory containing Goose SQL migrations")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: mobius-migrate [-dir path] {up|status|down}")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *dir, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, dir, action string) error {
	if action != "up" && action != "status" && action != "down" {
		return fmt.Errorf("unknown migration command %q", action)
	}
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return err
	}
	if cfg.Database == nil {
		return errors.New("DB_HOST is required for migrations")
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	db, err := database.Open(*cfg.Database)
	if err != nil {
		return fmt.Errorf("initialize PostgreSQL: %w", err)
	}
	pool, err := db.DB()
	if err != nil {
		return fmt.Errorf("get PostgreSQL connection pool: %w", err)
	}
	defer pool.Close()

	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, pool, root.FS(), goose.WithSessionLocker(locker))
	if errors.Is(err, goose.ErrNoMigrations) {
		fmt.Println("No SQL migrations found.")
		return nil
	}
	if err != nil {
		return err
	}

	switch action {
	case "up":
		results, err := provider.Up(ctx)
		for _, result := range results {
			fmt.Println(result)
		}
		if err == nil && len(results) == 0 {
			fmt.Println("No pending migrations.")
		}
		return err
	case "down":
		result, err := provider.Down(ctx)
		if errors.Is(err, goose.ErrNoNextVersion) {
			fmt.Println("No applied migrations.")
			return nil
		}
		if err == nil {
			fmt.Println(result)
		}
		return err
	default:
		statuses, err := provider.Status(ctx)
		for _, status := range statuses {
			fmt.Printf("%s\t%s\n", status.State, path.Base(status.Source.Path))
		}
		return err
	}
}

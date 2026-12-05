package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"syscall"

	"github.com/pressly/goose/v3"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/migrations"
)

func main() {
	dir := flag.String("dir", "", "use SQL migrations from this directory instead of the embedded files")
	from := flag.String("from", "", "read a PostgreSQL identity JSON export for import-postgres")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: mobius-migrate [-dir path] {up|status|down}\n       mobius-migrate -from export.json import-postgres")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if (flag.Arg(0) == "import-postgres") != (*from != "") || (*from != "" && *dir != "") {
		flag.Usage()
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *dir, flag.Arg(0), *from); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, dir, action, from string) error {
	if action != "up" && action != "status" && action != "down" && action != "import-postgres" {
		return fmt.Errorf("unknown migration command %q", action)
	}
	rootDir, err := config.LoadDataDir(os.LookupEnv)
	if err != nil {
		return err
	}
	var source fs.FS
	if dir != "" {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		source = root.FS()
	}
	dbPath, err := database.PrepareDataDir(rootDir)
	if err != nil {
		return err
	}
	db, err := database.OpenSQLite(ctx, dbPath)
	if err != nil {
		return err
	}
	defer db.Pool.Close()
	if action == "import-postgres" {
		return importPostgres(ctx, db.Pool, from)
	}

	provider, err := migrations.Provider(db.Pool, source)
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

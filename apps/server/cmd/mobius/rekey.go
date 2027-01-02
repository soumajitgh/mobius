package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"gorm.io/gorm"
)

func runRekey(args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "usage: mobius rekey-agent-creds < new-token-input")
		return 2
	}
	if err := config.LoadDotEnv(); err != nil {
		fmt.Fprintln(os.Stderr, "rekey stored credentials:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := rekey(ctx, os.Stdin, os.LookupEnv); err != nil {
		fmt.Fprintln(os.Stderr, "rekey stored credentials:", err)
		return 1
	}
	return 0
}

func rekey(ctx context.Context, input io.Reader, lookup func(string) (string, bool)) error {
	data, err := config.LoadDataDir(lookup)
	if err != nil {
		return err
	}
	raw, _ := lookup("MOBIUS_SERVER_SECRET_TOKEN")
	old, err := config.DecodeSecretToken(raw)
	if err != nil {
		return err
	}
	defer clear(old)
	line := bufio.NewScanner(input)
	if !line.Scan() {
		if err := line.Err(); err != nil {
			return err
		}
		return errors.New("provide the new MOBIUS_SERVER_SECRET_TOKEN on standard input")
	}
	defer clear(line.Bytes())
	next, err := config.DecodeSecretToken(line.Text())
	if err != nil {
		return fmt.Errorf("new token: %w", err)
	}
	defer clear(next)
	store, err := filestore.New(data.LLMStorePath(), old)
	if err != nil {
		return err
	}
	// Git provider tokens and stored secrets live in SQLite. Reseal them in a
	// transaction that commits only after the LLM store accepts the new key.
	if _, err := os.Stat(data.DatabasePath()); errors.Is(err, os.ErrNotExist) {
		return store.Rekey(ctx, next)
	} else if err != nil {
		return err
	}
	db, err := database.OpenSQLite(ctx, data.DatabasePath())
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
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := gitprovider.Rekey(ctx, tx, old, next); err != nil {
			return err
		}
		if err := secretstore.Rekey(ctx, tx, old, next); err != nil {
			return err
		}
		return store.Rekey(ctx, next)
	})
}

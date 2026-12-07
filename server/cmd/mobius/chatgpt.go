package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/llm/filestore"
	"github.com/soumajitgh/mobius/server/internal/llm/providers/chatgpt"
)

func runChatGPT(command string, args []string) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	owner := flags.String("owner", "", "Mobius account ID")
	id := flags.String("id", "", "connection ID")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	ownerID, err := uuid.Parse(*owner)
	if err != nil || ownerID == uuid.Nil || !llm.ValidID(*id) || flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: mobius", command, "-owner ACCOUNT_ID -id CONNECTION_ID")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := chatGPTCommand(ctx, command, ownerID, *id); err != nil {
		fmt.Fprintln(os.Stderr, command+":", err)
		return 1
	}
	return 0
}

func chatGPTCommand(ctx context.Context, command string, owner uuid.UUID, id string) error {
	if err := config.LoadDotEnv(); err != nil {
		return err
	}
	layout, err := config.LoadDataDir(os.LookupEnv)
	if err != nil {
		return err
	}
	secret, err := config.DecodeSecretToken(os.Getenv("MOBIUS_SECRET_TOKEN"))
	if err != nil {
		return err
	}
	defer clear(secret)
	if command == "connect-chatgpt" {
		if err := verifyChatGPTOwner(ctx, layout.DatabasePath(), owner); err != nil {
			return err
		}
	}
	store, err := filestore.New(layout.LLMStorePath(), secret)
	if err != nil {
		return err
	}
	service := llm.NewService(store, nil, chatgpt.New(nil))
	if command == "signout-chatgpt" {
		if err := service.SignOutChatGPT(ctx, owner, id); err != nil {
			return err
		}
		_, err := fmt.Fprintln(os.Stdout, "Signed out of the ChatGPT connection.")
		return err
	}
	_, err = service.ConnectChatGPT(ctx, owner, id, func(_ context.Context, address string) error {
		_, err := fmt.Fprintln(os.Stdout, "Open this address in a browser on this computer to continue with ChatGPT.\n"+address)
		return err
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, "Saved the ChatGPT connection.")
	return err
}

func verifyChatGPTOwner(ctx context.Context, path string, owner uuid.UUID) error {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("complete Mobius onboarding before connecting ChatGPT")
		}
		return err
	}
	db, err := database.OpenSQLite(ctx, path)
	if err != nil {
		return err
	}
	defer db.Pool.Close()
	account, err := identitysqlite.New(db.DB).Get(ctx, owner)
	if errors.Is(err, identity.ErrMissing) || (err == nil && !account.IsActive) {
		return errors.New("Mobius account is missing or inactive")
	}
	return err
}

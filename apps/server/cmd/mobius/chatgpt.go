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
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers/chatgpt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/config"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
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
	var ownerID uuid.UUID
	if *owner != "" {
		parsed, err := uuid.Parse(*owner)
		if err != nil || parsed == uuid.Nil {
			fmt.Fprintln(os.Stderr, "invalid Mobius account ID")
			return 2
		}
		ownerID = parsed
	}
	if !llm.ValidID(*id) || flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: mobius", command, "-id CONNECTION_ID")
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
	secret, err := config.DecodeSecretToken(os.Getenv("MOBIUS_SERVER_SECRET_TOKEN"))
	if err != nil {
		return err
	}
	defer clear(secret)
	soleOwner, err := chatGPTOwner(ctx, layout.DatabasePath())
	if err != nil {
		return err
	}
	if owner != uuid.Nil && owner != soleOwner {
		return errors.New("account ID does not match the Mobius owner")
	}
	owner = soleOwner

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

func chatGPTOwner(ctx context.Context, path string) (uuid.UUID, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return uuid.Nil, errors.New("complete Mobius onboarding before managing ChatGPT")
		}
		return uuid.Nil, err
	}
	db, err := database.OpenSQLite(ctx, path)
	if err != nil {
		return uuid.Nil, err
	}
	defer db.Pool.Close()
	account, err := identitysqlite.New(db.DB).Owner(ctx)
	if errors.Is(err, identity.ErrMissing) {
		return uuid.Nil, errors.New("complete Mobius onboarding before managing ChatGPT")
	}
	return account.ID, err
}

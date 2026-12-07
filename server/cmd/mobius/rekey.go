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

	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/llm/filestore"
)

func runRekey(args []string) int {
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "usage: mobius rekey-agent-creds < new-token-input")
		return 2
	}
	if err := config.LoadDotEnv(); err != nil {
		fmt.Fprintln(os.Stderr, "rekey agent credentials:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := rekey(ctx, os.Stdin, os.LookupEnv); err != nil {
		fmt.Fprintln(os.Stderr, "rekey agent credentials:", err)
		return 1
	}
	return 0
}

func rekey(ctx context.Context, input io.Reader, lookup func(string) (string, bool)) error {
	data, err := config.LoadDataDir(lookup)
	if err != nil {
		return err
	}
	raw, _ := lookup("MOBIUS_SECRET_TOKEN")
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
		return errors.New("provide the new MOBIUS_SECRET_TOKEN on standard input")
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
	return store.Rekey(ctx, next)
}

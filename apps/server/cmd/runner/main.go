package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/browser"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/editor"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/terminal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == "healthcheck" {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return runner.CheckHealth(probe, runner.LocalURL)
	}
	if len(args) == 1 && args[0] == protocol.HostCommand {
		return runner.SessionHost(ctx, os.Stdin, os.Stdout)
	}
	if len(args) == 1 && args[0] == protocol.HarnessCheckCommand {
		return runner.HarnessCheck(ctx, os.Stdin, os.Stdout)
	}
	if len(args) == 1 && args[0] == protocol.TerminalCommand {
		code, err := terminal.Run(ctx, os.Stdin, os.Stdout, terminal.Options{
			Dir: protocol.WorkspaceRoot, Shell: []string{"bash", "-l"},
		})
		if err != nil {
			return err
		}
		os.Exit(code)
	}
	if len(args) == 1 && args[0] == protocol.BrowserMCPCommand {
		code, err := browser.RunMCP(ctx, browser.Dir(protocol.BrowserDir))
		if err != nil {
			return err
		}
		os.Exit(code)
	}
	if len(args) == 1 && args[0] == protocol.BrowserViewCommand {
		return browser.RunView(ctx, os.Stdin, os.Stdout, browser.Dir(protocol.BrowserDir))
	}
	if len(args) == 1 && args[0] == protocol.EditorCommand {
		return editor.Run(ctx, os.Stdin, os.Stdout, editor.Options{})
	}
	if len(args) != 0 {
		return fmt.Errorf("usage: mobius-runner [healthcheck | %s | %s | %s | %s | %s | %s]",
			protocol.HostCommand, protocol.HarnessCheckCommand, protocol.TerminalCommand, protocol.BrowserMCPCommand, protocol.BrowserViewCommand, protocol.EditorCommand)
	}
	return runner.Run(ctx)
}

// Command openapi writes the API contract that the server's routes describe to
// the file named by its argument. Run it through make generate.
package main

import (
	"fmt"
	"os"

	"github.com/soumajitgh/mobius/apps/server/internal/transport/httpserver"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "openapi:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: openapi FILE")
	}
	contract, err := httpserver.Contract()
	if err != nil {
		return err
	}
	return os.WriteFile(args[0], contract, 0o644)
}

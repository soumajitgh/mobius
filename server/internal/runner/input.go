package runner

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

var errTooLarge = errors.New("request is too large")

// readRequest decodes the first line of input into req.
func readRequest(input *bufio.Reader, req any) error {
	var line []byte
	for {
		chunk, more, err := input.ReadLine()
		if err != nil {
			return fmt.Errorf("read request: %w", err)
		}
		line = append(line, chunk...)
		if len(line) > protocol.MaxRequestBytes {
			return errTooLarge
		}
		if !more {
			break
		}
	}
	if err := json.Unmarshal(line, req); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}
	return nil
}

// readCommands sends each command line until input ends.
func readCommands(input *bufio.Reader, commands chan<- protocol.Command) {
	defer close(commands)
	for {
		var c protocol.Command
		err := readRequest(input, &c)
		var syntax *json.SyntaxError
		var mistyped *json.UnmarshalTypeError
		switch {
		case err == nil:
			commands <- c
		case errors.As(err, &syntax), errors.As(err, &mistyped), errors.Is(err, errTooLarge):
			// A line that does not decode is skipped.
		default:
			// Input ended or broke.
			return
		}
	}
}

package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// TerminalCommand runs an interactive shell in the workspace. The server
// writes input and resize frames to the runner's stdin; the runner writes
// output and title frames to its stdout. Closing stdin ends the shell and
// every process it started.
const TerminalCommand = "terminal"

// Terminal frame kinds. A frame is its kind, the payload's length as a
// big-endian uint32, then the payload.
const (
	// TerminalInput carries keystrokes and pasted text for the shell.
	TerminalInput byte = 'i'
	// TerminalResize carries the terminal's size: columns then rows, each a
	// big-endian uint16.
	TerminalResize byte = 'r'
	// TerminalOutput carries what the shell wrote to its terminal.
	TerminalOutput byte = 'o'
	// TerminalTitle names the program in the terminal's foreground, such as
	// bash, npm or vim, as editors name their terminal tabs.
	TerminalTitle byte = 't'
)

// MaxTerminalFrame bounds one frame's payload.
const MaxTerminalFrame = 64 << 10

var errTerminalFrame = errors.New("invalid terminal frame")

// WriteTerminalFrame writes one frame.
func WriteTerminalFrame(w io.Writer, kind byte, payload []byte) error {
	if len(payload) > MaxTerminalFrame {
		return fmt.Errorf("%w: %d bytes", errTerminalFrame, len(payload))
	}
	frame := make([]byte, 5+len(payload))
	frame[0] = kind
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(payload)))
	copy(frame[5:], payload)
	_, err := w.Write(frame)
	return err
}

// ReadTerminalFrame reads one frame. It returns io.EOF only between frames.
func ReadTerminalFrame(r io.Reader) (byte, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, nil, errTerminalFrame
		}
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > MaxTerminalFrame {
		return 0, nil, fmt.Errorf("%w: %d bytes", errTerminalFrame, n)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, errTerminalFrame
	}
	return head[0], payload, nil
}

// ResizePayload encodes a terminal size for a TerminalResize frame.
func ResizePayload(cols, rows uint16) []byte {
	var b [4]byte
	binary.BigEndian.PutUint16(b[:2], cols)
	binary.BigEndian.PutUint16(b[2:], rows)
	return b[:]
}

// ParseResize decodes a TerminalResize payload.
func ParseResize(p []byte) (cols, rows uint16, ok bool) {
	if len(p) != 4 {
		return 0, 0, false
	}
	cols, rows = binary.BigEndian.Uint16(p[:2]), binary.BigEndian.Uint16(p[2:])
	return cols, rows, cols > 0 && rows > 0
}

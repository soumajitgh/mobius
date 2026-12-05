// Package acp wraps the ACP SDK with the Runner's stdio and callback policy.
package acp

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

var errFrame = errors.New("invalid ACP frame")

// frameReader presents only complete, bounded NDJSON objects to the SDK.
type frameReader struct {
	input *bufio.Reader
	limit int
	frame []byte
	ready <-chan struct{}
}

// promptWriter signals a prompt's successful stdio write before cancellation.
// The pinned SDK writes one complete JSON-RPC frame per Write call.
type promptWriter struct {
	output io.Writer
	mu     sync.Mutex
	sent   func()
}

func (w *promptWriter) Write(frame []byte) (int, error) {
	n, err := w.output.Write(frame)
	if err != nil || n != len(frame) {
		return n, err
	}
	var header struct {
		Method string `json:"method"`
	}
	if json.Unmarshal(frame, &header) == nil && header.Method == "session/prompt" {
		w.mu.Lock()
		if w.sent != nil {
			w.sent()
			w.sent = nil
		}
		w.mu.Unlock()
	}
	return n, nil
}

func (r *frameReader) Read(p []byte) (int, error) {
	<-r.ready
	for len(r.frame) == 0 {
		var line []byte
		for {
			part, err := r.input.ReadSlice('\n')
			if len(line)+len(part) > r.limit {
				return 0, errFrame
			}
			if err == io.EOF && len(line)+len(part) != 0 {
				return 0, errFrame
			}
			if err != nil && err != bufio.ErrBufferFull {
				return 0, err
			}
			line = append(line, part...)
			if err == nil {
				break
			}
		}
		var header struct {
			Version string `json:"jsonrpc"`
		}
		if json.Unmarshal(line, &header) != nil || header.Version != "2.0" {
			return 0, errFrame
		}
		r.frame = line
	}
	n := copy(p, r.frame)
	r.frame = r.frame[n:]
	return n, nil
}

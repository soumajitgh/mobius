package acp

import (
	"bufio"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBoundedACPFrames(t *testing.T) {
	const frame = "{\"jsonrpc\":\"2.0\",\"id\":1}\n"
	for _, test := range []struct {
		data  string
		limit int
		valid bool
	}{
		{frame + frame, len(frame), true},
		{frame, len(frame) - 1, false},
		{strings.TrimSuffix(frame, "\n"), len(frame), false},
		{"{\"bad\":\"2.0\"}\n", 100, false},
		{strings.Repeat("x", 16<<10), 64, false},
	} {
		gate := make(chan struct{})
		close(gate)
		reader := &frameReader{input: bufio.NewReaderSize(strings.NewReader(test.data), 16), limit: test.limit, ready: gate}
		got, err := io.ReadAll(reader)
		if test.valid {
			require.NoError(t, err)
			require.Equal(t, test.data, string(got))
		} else {
			require.ErrorIs(t, err, errFrame)
		}
	}
}

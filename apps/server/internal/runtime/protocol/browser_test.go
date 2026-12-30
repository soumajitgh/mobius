package protocol

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestImagePayloadRoundTrip(t *testing.T) {
	head := BrowserFrameHeader{Tab: "T1", Width: 320, Height: 180, Time: 1700000000123}
	jpeg := []byte{0xff, 0xd8, 0xff, 0xd9}
	payload, err := ImagePayload(head, jpeg)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteBrowserFrame(&buf, BrowserFrame, payload); err != nil {
		t.Fatal(err)
	}
	kind, got, err := ReadBrowserFrame(&buf)
	if err != nil || kind != BrowserFrame {
		t.Fatalf("read frame = %q, %v", kind, err)
	}
	gotHead, gotJPEG, err := ParseImage(got)
	if err != nil || gotHead != head || !bytes.Equal(gotJPEG, jpeg) {
		t.Fatalf("parse = %+v, %x, %v", gotHead, gotJPEG, err)
	}
	if _, _, err := ReadBrowserFrame(&buf); !errors.Is(err, io.EOF) {
		t.Fatalf("read after the last frame = %v, want EOF", err)
	}
}

func TestParseImageRejectsBadHeaders(t *testing.T) {
	for _, p := range [][]byte{nil, {0, 0}, {0, 0, 0, 9, '{'}, {0, 0, 0, 1, 'x'}} {
		if _, _, err := ParseImage(p); err == nil {
			t.Errorf("ParseImage(%x) accepted a bad payload", p)
		}
	}
}

func TestBrowserFrameLimit(t *testing.T) {
	if err := WriteBrowserFrame(io.Discard, BrowserFrame, make([]byte, MaxBrowserFrame+1)); err == nil {
		t.Fatal("wrote a frame over the limit")
	}
	// Terminal frames keep their smaller limit.
	if err := WriteTerminalFrame(io.Discard, TerminalOutput, make([]byte, MaxTerminalFrame+1)); err == nil {
		t.Fatal("wrote a terminal frame over its limit")
	}
}

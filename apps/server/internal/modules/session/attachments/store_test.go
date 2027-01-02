package attachments

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"testing"
)

func TestDecodeImageDimensions(t *testing.T) {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 12, 8))
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	w, h, err := decodeImageDimensions("image/png", buf.Bytes())
	if err != nil || w != 12 || h != 8 {
		t.Fatalf("png dimensions = (%d, %d, %v), want (12, 8, nil)", w, h, err)
	}

	// Minimal VP8X WebP header with width=320, height=240 (stored as n-1).
	webp := make([]byte, 30)
	copy(webp[0:4], "RIFF")
	binary.LittleEndian.PutUint32(webp[4:8], 22)
	copy(webp[8:12], "WEBP")
	copy(webp[12:16], "VP8X")
	binary.LittleEndian.PutUint32(webp[16:20], 10)
	// width-1 = 319 = 0x00013f
	webp[24], webp[25], webp[26] = 0x3f, 0x01, 0x00
	// height-1 = 239 = 0x0000ef
	webp[27], webp[28], webp[29] = 0xef, 0x00, 0x00
	w, h, err = decodeImageDimensions("image/webp", webp)
	if err != nil || w != 320 || h != 240 {
		t.Fatalf("webp dimensions = (%d, %d, %v), want (320, 240, nil)", w, h, err)
	}
}

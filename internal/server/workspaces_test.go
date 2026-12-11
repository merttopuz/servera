package server

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func pngOf(w, h int) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

func TestCheckLogo(t *testing.T) {
	if ct, err := checkLogo(pngOf(256, 256)); err != nil || ct != "image/png" {
		t.Fatalf("a square PNG: %q %v", ct, err)
	}
	for name, data := range map[string][]byte{
		"not square": pngOf(300, 200),
		"too small":  pngOf(8, 8),
		"svg":        []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"html":       []byte(`<html><script>alert(1)</script></html>`),
		"truncated":  pngOf(64, 64)[:40],
	} {
		if _, err := checkLogo(data); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

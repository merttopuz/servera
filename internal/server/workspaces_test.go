package server

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/google/uuid"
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

func TestOthersBuiltImage(t *testing.T) {
	own := uuid.MustParse("01a2617f-d163-72e1-b2d5-2cb592687f58")
	other := "01a2617f-d163-72e1-b2d5-000000000001"
	dep := "01a2617f-d163-72e1-b2d5-000000000002"
	for image, want := range map[string]bool{
		"servera/" + other + ":" + dep:                 true,
		"docker.io/servera/" + other + ":" + dep:       true,
		"index.docker.io/servera/" + other + ":" + dep: true,
		"SERVERA/" + other + ":" + dep:                 true,
		"servera/" + own.String() + ":" + dep:          false, // its own, a rollback
		"servera/postgres:18-dev":                      false,
		"nginx:alpine":                                 false,
		"ghcr.io/servera/" + other + ":" + dep:         false, // another registry: pulled, not local
	} {
		if got := othersBuiltImage(image, own); got != want {
			t.Errorf("%s: %v, want %v", image, got, want)
		}
	}
}

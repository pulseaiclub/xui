package graphics

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

func TestQuantize6(t *testing.T) {
	if q := quantize6(65535, 0, 0); q != 180 {
		t.Fatalf("red idx=%d, want 180", q)
	}
	if q := quantize6(0, 65535, 0); q != 30 {
		t.Fatalf("green idx=%d, want 30", q)
	}
	if q := quantize6(0, 0, 65535); q != 5 {
		t.Fatalf("blue idx=%d, want 5", q)
	}
	if q := quantize6(0, 0, 0); q != 0 {
		t.Fatalf("black idx=%d, want 0", q)
	}
}

func TestEncodeSixelSolidColor(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 2; x++ {
			img.Set(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	out := encodeSixel(img)
	s := string(out)
	if !strings.HasPrefix(s, "\x1bP0;0;8q") {
		t.Fatalf("missing DCS introducer: %q", s)
	}
	if !strings.HasPrefix(s[8:], "\"1;1;2;3") {
		t.Fatalf("missing raster attributes: %q", s)
	}
	if !strings.HasSuffix(s, "\x1b\\") {
		t.Fatalf("missing ST: %q", s)
	}
	// Red → cube index 180 → register 181.
	if !strings.Contains(s, "#181") {
		t.Fatalf("missing red register: %q", s)
	}
	// 3 rows → bits 0,1,2 set → char '?'+0b111 = 'F', twice (2 columns).
	if !strings.Contains(s, "FF") {
		t.Fatalf("missing sixel data: %q", s)
	}
}

func TestEncodeSixelBands(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1, 7))
	for y := 0; y < 7; y++ {
		img.Set(0, y, color.RGBA{R: 0, G: 255, B: 0, A: 255})
	}
	out := string(encodeSixel(img))
	// 7 rows → two bands separated by DECGNL '-'.
	if strings.Count(out, "-") != 1 {
		t.Fatalf("expected 1 band separator, got %q", out)
	}
}

func TestEncodeSixelTransparent(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	out := encodeSixel(img)
	if out == nil {
		t.Fatal("nil output for transparent image")
	}
	// An invisible image emits no band data: the stream ends right after the
	// last palette entry, with no sixel characters in between.
	if !strings.HasSuffix(string(out), ";100;100;100\x1b\\") {
		t.Fatalf("band data emitted for empty image: %q", out)
	}
}

package graphics

import (
	"image"
	"image/color"
	"testing"

	"github.com/pulseaiclub/xui/cell"
)

func halfBlockOf(t *testing.T, top, bottom color.NRGBA) cell.Cell {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 1, 2))
	img.SetNRGBA(0, 0, top)
	img.SetNRGBA(0, 1, bottom)
	cells := encodeHalfblocks(img)
	if len(cells) != 1 {
		t.Fatalf("got %d cells, want 1", len(cells))
	}
	return cells[0]
}

func TestHalfBlockTwoTone(t *testing.T) {
	// Red over blue: red is the brighter pixel, it stays the foreground.
	c := halfBlockOf(t, color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255})
	if c.Char != "▀" || c.Width != 1 {
		t.Fatalf("char %q, want upper half block", c.Char)
	}
	if c.Style.Fg != cell.RGBColor(255, 0, 0) || c.Style.Bg != cell.RGBColor(0, 0, 255) {
		t.Fatalf("colors %+v", c.Style)
	}
}

func TestHalfBlockBrighterPixelIsForeground(t *testing.T) {
	// Blue over red: red is brighter, so it becomes the foreground and the
	// lower half block draws it.
	c := halfBlockOf(t, color.NRGBA{B: 255, A: 255}, color.NRGBA{R: 255, A: 255})
	if c.Char != "▄" {
		t.Fatalf("char %q, want lower half block", c.Char)
	}
	if c.Style.Fg != cell.RGBColor(255, 0, 0) || c.Style.Bg != cell.RGBColor(0, 0, 255) {
		t.Fatalf("colors %+v", c.Style)
	}
	// Equal brightness keeps the upper block.
	if c := halfBlockOf(t, color.NRGBA{A: 255}, color.NRGBA{A: 255}); c.Char != "▀" {
		t.Fatalf("char %q, want upper half block", c.Char)
	}
}

func TestHalfBlockTransparentTop(t *testing.T) {
	c := halfBlockOf(t, color.NRGBA{}, color.NRGBA{G: 255, A: 255})
	if c.Char != "▄" {
		t.Fatalf("char %q, want lower half block", c.Char)
	}
	if c.Style.Fg != cell.RGBColor(0, 255, 0) || c.Style.Bg != (cell.Color{}) {
		t.Fatalf("bg should stay default: %+v", c.Style)
	}
}

func TestHalfBlockTransparentBottom(t *testing.T) {
	c := halfBlockOf(t, color.NRGBA{G: 255, A: 255}, color.NRGBA{})
	if c.Char != "▀" || c.Style.Fg != cell.RGBColor(0, 255, 0) || c.Style.Bg != (cell.Color{}) {
		t.Fatalf("got %q %+v", c.Char, c.Style)
	}
	// Both transparent: nothing to draw, and no color change either.
	c = halfBlockOf(t, color.NRGBA{R: 255}, color.NRGBA{})
	if c.Char != " " || c.Style != (cell.Style{}) {
		t.Fatalf("got %q %+v", c.Char, c.Style)
	}
}

func TestHalfBlockImageResizeAndCache(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 50))
	h := NewHalfBlockImage(img)
	if w, hh := h.CellSize(); w != 0 || hh != 0 {
		t.Fatalf("sized before Resize: %dx%d", w, hh)
	}
	if w, hh := h.NaturalCellSize(); w != 100 || hh != 25 {
		t.Fatalf("natural = %dx%d, want 100x25", w, hh)
	}
	h.Resize(10, 10)
	if w, hh := h.CellSize(); w != 10 || hh != 3 {
		t.Fatalf("cell size %dx%d, want 10x3", w, hh)
	}
	if len(h.cells) != 30 {
		t.Fatalf("got %d cells", len(h.cells))
	}
	first := h.cells
	h.Resize(10, 10) // identical: no re-encode
	if &h.cells[0] != &first[0] {
		t.Fatal("an identical Resize re-encoded the image")
	}
	// Scale mode fills the area.
	h.ResizeTo(ResizeOptions{Mode: ResizeScale}, 20, 10)
	// 20×10 cells are 20×20 px at 1×2: a 2:1 image fills the width.
	if w, hh := h.CellSize(); w != 20 || hh != 5 {
		t.Fatalf("scaled cell size %dx%d, want 20x5", w, hh)
	}
	h.Destroy()
	if w, hh := h.CellSize(); w != 0 || hh != 0 {
		t.Fatalf("sized after Destroy: %dx%d", w, hh)
	}
}

func TestHalfBlockImageOddHeightIsPaddedWithTransparentCells(t *testing.T) {
	// 3 pixel rows at 1×2 "font" → 2 cells; the fourth pixel row of the
	// padded image is transparent, so the last cell has no background.
	img := solid(1, 3, color.NRGBA{R: 255, A: 255})
	h := NewHalfBlockImage(img)
	h.Resize(1, 5)
	if w, hh := h.CellSize(); w != 1 || hh != 2 {
		t.Fatalf("cell size %dx%d, want 1x2", w, hh)
	}
	if h.cells[0].Char != "▀" || h.cells[0].Style.Bg != cell.RGBColor(255, 0, 0) {
		t.Fatalf("cell 0 = %q %+v", h.cells[0].Char, h.cells[0].Style)
	}
	if h.cells[1].Char != "▀" || h.cells[1].Style.Bg != (cell.Color{}) {
		t.Fatalf("cell 1 = %q %+v, want red on the default background", h.cells[1].Char, h.cells[1].Style)
	}
}

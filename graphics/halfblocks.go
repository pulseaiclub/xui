package graphics

import (
	"image"
	"image/color"

	"github.com/pulseaiclub/xui/cell"
	"github.com/pulseaiclub/xui/screen"
)

// transparentEnough is the alpha below which a pixel counts as transparent
// and falls back to the terminal background.
const transparentEnough = 50

// HalfBlockImage renders with half-block characters: ▀ with the upper pixel
// as foreground and the lower as background. It is plain cells, so it needs
// no engine, works on any terminal, and clips and scrolls with the window.
type HalfBlockImage struct {
	src    image.Image
	opts   ResizeOptions
	area   image.Point
	cells  []cell.Cell
	width  int
	height int
}

func (hb *HalfBlockImage) Protocol() ProtocolType { return ProtocolHalfblocks }

// Draw writes the image cells at the window origin.
func (hb *HalfBlockImage) Draw(win screen.Window) {
	for i, c := range hb.cells {
		y := i / hb.width
		win.SetCell(i-y*hb.width, y, c)
	}
}

// Destroy frees the encoded cells.
func (hb *HalfBlockImage) Destroy() {
	hb.cells = nil
	hb.width, hb.height = 0, 0
}

func (hb *HalfBlockImage) CellSize() (w, h int) { return hb.width, hb.height }

// NaturalCellSize is the image's size in half-block cells at its pixel size:
// one column per pixel column, one row per two pixel rows.
func (hb *HalfBlockImage) NaturalCellSize() (w, h int) {
	c := naturalCells(hb.src.Bounds().Dx(), hb.src.Bounds().Dy(), FontSize{Width: 1, Height: 2})
	return c.X, c.Y
}

// Resize fits the image into the w×h cell area with DefaultResizeOptions.
func (hb *HalfBlockImage) Resize(w, h int) { hb.ResizeTo(DefaultResizeOptions, w, h) }

// ResizeTo re-encodes the image into the w×h cell area. A cell is one column
// wide and two pixel rows tall — the usual font aspect ratio; the real font
// size would only matter for unusual fonts, and halfblocks work without one.
func (hb *HalfBlockImage) ResizeTo(opts ResizeOptions, w, h int) {
	if w <= 0 || h <= 0 {
		hb.Destroy()
		return
	}
	if hb.cells != nil && hb.opts == opts && hb.area.X == w && hb.area.Y == h {
		return
	}
	hb.opts, hb.area = opts, image.Point{X: w, Y: h}
	pix, cells := resizeForCells(hb.src, w, h, FontSize{Width: 1, Height: 2}, opts, color.NRGBA{})
	hb.width, hb.height = cells.X, cells.Y
	hb.cells = encodeHalfblocks(pix)
}

// encodeHalfblocks turns every two vertically stacked pixels into one cell.
func encodeHalfblocks(pix *image.NRGBA) []cell.Cell {
	b := pix.Bounds()
	w, h := b.Dx(), b.Dy()/2
	cells := make([]cell.Cell, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			cells[y*w+x] = halfBlockCell(pix.NRGBAAt(b.Min.X+x, b.Min.Y+2*y), pix.NRGBAAt(b.Min.X+x, b.Min.Y+2*y+1))
		}
	}
	return cells
}

// halfBlockCell picks the glyph and colors for a top and a bottom pixel.
//
// A transparent pixel falls back to the terminal background, so it must not
// be the foreground: ▀ shows the foreground on top, ▄ at the bottom, and the
// other half is the background. With both pixels opaque, the brighter one is
// drawn as the foreground, which keeps light detail crisp on the dark
// backgrounds terminals usually have.
func halfBlockCell(top, bottom color.NRGBA) cell.Cell {
	switch {
	case top.A < transparentEnough && bottom.A < transparentEnough:
		return cell.Cell{Char: " ", Width: 1}
	case top.A < transparentEnough:
		return cell.Cell{Char: "▄", Width: 1, Style: cell.Style{Fg: rgbColor(bottom)}}
	case bottom.A < transparentEnough:
		return cell.Cell{Char: "▀", Width: 1, Style: cell.Style{Fg: rgbColor(top)}}
	case luminance(bottom) > luminance(top):
		return cell.Cell{Char: "▄", Width: 1, Style: cell.Style{Fg: rgbColor(bottom), Bg: rgbColor(top)}}
	default:
		return cell.Cell{Char: "▀", Width: 1, Style: cell.Style{Fg: rgbColor(top), Bg: rgbColor(bottom)}}
	}
}

func rgbColor(c color.NRGBA) cell.Color {
	return cell.RGBColor(c.R, c.G, c.B)
}

// luminance is the relative brightness of a pixel, Rec. 709 weights.
func luminance(c color.NRGBA) uint32 {
	return 2126*uint32(c.R) + 7152*uint32(c.G) + 722*uint32(c.B)
}

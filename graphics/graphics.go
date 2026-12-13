// Package graphics implements terminal image protocols — kitty graphics
// (APC, placed with unicode placeholders), iTerm2 inline images (OSC 1337),
// sixel (DCS), and half-block cells — plus the placement diff that keeps
// protocol images on screen across frames. The engine's XUI implements
// [Engine]; applications hold [Image] values and draw them into a window.
package graphics

import (
	"image"
	"image/color"
	"io"
	"strconv"

	"github.com/pulseaiclub/xui/cell"
	"github.com/pulseaiclub/xui/screen"
)

// Engine is the subset of the xui engine the protocols need: the cell size
// in pixels for sizing, protocol ids for terminal-side image handles,
// placement queueing, direct control writes for teardown, and the two
// settings every image sequence depends on, tmux passthrough and the
// background color. *xui.XUI implements it; keeping it an interface lets
// this package stay independent of the engine.
type Engine interface {
	CellPixelSize() (w, h int)
	NextGraphicID() uint64
	AddPlacement(p *Placement)
	WriteControl(s string)
	// Tmux reports whether image escapes must be wrapped for tmux
	// passthrough to reach the terminal.
	Tmux() bool
	// ImageBackground is the color transparent pixels are composited onto.
	// Fully transparent keeps the image's own alpha.
	ImageBackground() color.NRGBA
	// KittyOptions configures the images NewKittyImage creates.
	KittyOptions() KittyOptions
}

// Placement is a graphics-protocol image drawn outside the cell grid (kitty
// transmission, sixel, iTerm2). ReconcilePlacements runs every frame: a
// placement that disappeared since the last frame is deleted, a new one is
// written, and an identical one (same image, size, and origin) is left
// untouched so the terminal keeps rendering the previously drawn image.
type Placement struct {
	ID       uint64
	Col, Row int
	W, H     int
	WriteTo  func(w io.Writer)
	// DeleteFn removes what WriteTo drew. Nil when the terminal cleans up
	// by itself (a kitty transmission without a placement).
	DeleteFn func(w io.Writer)
}

func samePlacement(p1, p2 *Placement) bool {
	return p1.ID == p2.ID && p1.Col == p2.Col && p1.Row == p2.Row && p1.W == p2.W && p1.H == p2.H
}

// ReconcilePlacements deletes stale placements and writes new ones. With
// fullRefresh every previous placement is deleted (the screen was cleared)
// and every current one is written. It returns the list to remember as the
// next frame's baseline.
func ReconcilePlacements(w io.Writer, last, next []*Placement, fullRefresh bool) []*Placement {
	if fullRefresh {
		for _, p := range last {
			deletePlacement(w, p)
		}
		last = nil
	}
	for _, p1 := range last {
		keep := false
		for _, p2 := range next {
			if samePlacement(p1, p2) {
				keep = true
				break
			}
		}
		if !keep {
			deletePlacement(w, p1)
		}
	}
	for _, p1 := range next {
		keep := false
		for _, p2 := range last {
			if samePlacement(p1, p2) {
				keep = true
				break
			}
		}
		if keep {
			continue
		}
		// Graphics protocols place images at the cursor, so move first. The
		// cell renderer repositions itself afterwards, so no desync.
		moveTo(w, p1.Col, p1.Row)
		p1.WriteTo(w)
	}
	return next
}

func deletePlacement(w io.Writer, p *Placement) {
	if p.DeleteFn != nil {
		p.DeleteFn(w)
	}
}

// moveTo positions the cursor at a zero-based column and row.
func moveTo(w io.Writer, col, row int) {
	_, _ = io.WriteString(w, csiUpto(col, row))
}

// csiUpto is CUP (cursor position) to a zero-based column and row.
func csiUpto(col, row int) string {
	return "\x1b[" + strconv.Itoa(row+1) + ";" + strconv.Itoa(col+1) + "H"
}

// Image is a static image on the screen. Create one with the engine's
// NewImage (or the package constructors), size it with Resize or ResizeTo
// to fit the target cell area, and call Draw from the widget's render pass
// every frame. Call Destroy when done.
//
// Kitty and half-block images are cells: they scroll and clip with the
// window they are drawn into. Sixel and iTerm2 images are one bitmap placed
// at the window origin, so they are skipped when they do not fit the window.
type Image interface {
	// Draw places the image at the window origin. Must be called every
	// frame the image is visible; identical placements are skipped.
	Draw(win screen.Window)
	// Destroy releases the image. It does not clear what was drawn: stop
	// drawing the image and clear its area, as for any other content.
	Destroy()
	// Resize fits the image into the w×h cell area with
	// DefaultResizeOptions: keeping the aspect ratio, never upscaling.
	Resize(w, h int)
	// ResizeTo fits the image into the w×h cell area with opts. It is free
	// to call every frame: the image is re-encoded only when the area, the
	// cell size or the options changed.
	ResizeTo(opts ResizeOptions, w, h int)
	// CellSize returns the image's size in cells after the last resize.
	CellSize() (w, h int)
	// NaturalCellSize returns the size the image covers in cells at its
	// pixel size, without any resizing.
	NaturalCellSize() (w, h int)
	// Protocol returns the rendering backend.
	Protocol() ProtocolType
}

// NewKittyImage renders via the kitty graphics protocol (APC), with the
// engine's KittyOptions.
func NewKittyImage(e Engine, img image.Image) *KittyImage {
	return NewKittyImageWithOptions(e, img, e.KittyOptions())
}

// NewIterm2Image renders via the iTerm2 inline-image protocol (OSC 1337).
func NewIterm2Image(e Engine, img image.Image) *Iterm2Image {
	return &Iterm2Image{bitmapBase{base: newBase(e, img)}}
}

// NewSixel renders via the sixel graphics protocol (DCS).
func NewSixel(e Engine, img image.Image) *Sixel {
	return &Sixel{bitmapBase{base: newBase(e, img)}}
}

// NewHalfBlockImage renders with half-block cells and needs no engine.
func NewHalfBlockImage(img image.Image) *HalfBlockImage {
	return &HalfBlockImage{src: img}
}

// ID returns the protocol id of img and whether it has one. Kitty, iTerm2
// and sixel images are id'd (the engine tracks their placements by it);
// half-block images are plain cells and have no id.
func ID(img Image) (uint64, bool) {
	switch img := img.(type) {
	case *KittyImage:
		return uint64(img.id), true
	case *Iterm2Image:
		return img.id, true
	case *Sixel:
		return img.id, true
	default:
		return 0, false
	}
}

// base is the state the engine-backed images share: the source, the
// terminal-side id, and the last resize, kept so that a ResizeTo with the
// same area, cell size and options does not re-encode anything.
type base struct {
	e     Engine
	src   image.Image
	id    uint64
	opts  ResizeOptions
	area  image.Point
	font  FontSize
	w, h  int // cell size
	pix   *image.NRGBA
	ready bool
}

func newBase(e Engine, img image.Image) base {
	return base{e: e, src: img, id: e.NextGraphicID()}
}

// fit scales the source for a w×h cell area. It returns the pixels, and
// whether they were recomputed since the last call (so the protocol must
// re-encode them). A zero area yields no pixels; an unknown cell size keeps
// the previous state until one is known.
func (b *base) fit(opts ResizeOptions, w, h int) (pix *image.NRGBA, changed bool) {
	if w <= 0 || h <= 0 {
		changed = b.ready && (b.w != 0 || b.h != 0)
		b.w, b.h, b.ready = 0, 0, true
		return nil, changed
	}
	fw, fh := b.e.CellPixelSize()
	if fw <= 0 || fh <= 0 {
		return nil, false
	}
	font := FontSize{Width: fw, Height: fh}
	if b.ready && b.opts == opts && b.area.X == w && b.area.Y == h && b.font == font && b.pix != nil {
		return b.pix, false
	}
	b.opts, b.area, b.font, b.ready = opts, image.Point{X: w, Y: h}, font, true
	b.pix = nil
	pix, cells := resizeForCells(b.src, w, h, font, opts, b.e.ImageBackground())
	b.pix, b.w, b.h = pix, cells.X, cells.Y
	return pix, true
}

func (b *base) CellSize() (w, h int) { return b.w, b.h }

func (b *base) NaturalCellSize() (w, h int) {
	if fw, fh := b.e.CellPixelSize(); fw > 0 && fh > 0 && b.src != nil {
		c := naturalCells(b.src.Bounds().Dx(), b.src.Bounds().Dy(), FontSize{Width: fw, Height: fh})
		return c.X, c.Y
	}
	return 0, 0
}

// bitmapBase is a base for the protocols that draw one escape sequence at
// the window origin (sixel, iTerm2).
type bitmapBase struct {
	base
	raw     []byte // the sequence as the protocol defines it
	wrapped []byte // raw in tmux passthrough, built on first use
}

// setSequence stores a newly encoded sequence.
func (b *bitmapBase) setSequence(raw []byte) {
	b.raw, b.wrapped = raw, nil
}

// sequence returns the encoded sequence, wrapped for tmux when the engine
// asks for it. The wrapped copy is kept: it is needed every frame the image
// is redrawn at a new position.
func (b *bitmapBase) sequence() []byte {
	if b.raw == nil || !b.e.Tmux() {
		return b.raw
	}
	if b.wrapped == nil {
		b.wrapped = []byte(TmuxPassthrough(string(b.raw)))
	}
	return b.wrapped
}

// eraseRows returns the sequence that erases a w×h cell area at col,row:
// ECH (erase in line) per row, after an SGR reset. ECH clears the text and
// the graphics plane of each cell, which a row of spaces does not: terminals
// keep bitmap pixels when something else is written over their cells, and
// the erase uses the current background color.
func eraseRows(col, row, w, h int) []byte {
	var b []byte
	b = append(b, "\x1b[m"...)
	for y := 0; y < h; y++ {
		b = append(b, csiUpto(col, row+y)...)
		b = append(b, "\x1b["...)
		b = strconv.AppendInt(b, int64(w), 10)
		b = append(b, 'X')
	}
	return b
}

// placeBitmap reserves the cells of a w×h image at the window origin and
// queues its placement: the sequence is written when the image is new or
// moved, and the area is erased when it goes away. The cells are reserved so
// the cell diff never paints text over the bitmap.
func (b *bitmapBase) placeBitmap(win screen.Window, sequence []byte) {
	col, row := win.Origin()
	w, h := b.w, b.h
	erase := eraseRows(col, row, w, h)
	b.e.AddPlacement(&Placement{
		ID:  b.id,
		Col: col,
		Row: row,
		W:   w,
		H:   h,
		WriteTo: func(w io.Writer) {
			// Erase first: whatever was in these cells (older text, a
			// previous image) would otherwise show through transparent
			// pixels.
			_, _ = w.Write(erase)
			_, _ = w.Write(sequence)
		},
		DeleteFn: func(w io.Writer) {
			_, _ = w.Write(erase)
		},
	})
}

// reserve marks the cells of the image as owned by a bitmap placement.
func (b *bitmapBase) reserve(win screen.Window) {
	for y := 0; y < b.h; y++ {
		for x := 0; x < b.w; x++ {
			win.SetCell(x, y, cell.Cell{Char: " ", Width: 1, Sixel: true})
		}
	}
}

// fits reports whether the image fits the window: a bitmap is placed at the
// window origin as a whole, so at the screen edge it would scroll or clip.
func (b *bitmapBase) fits(win screen.Window) bool {
	if b.w == 0 || b.h == 0 {
		return false
	}
	w, h := win.Size()
	return b.w <= w && b.h <= h
}
